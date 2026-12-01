package tailguard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/authz"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
)

const maxBody = 256 << 10

func (m *Module) register(mux *core.Mux) {
	human := authz.Gate(m.tn, authz.P(authz.FeatureEnroll, authz.LevelView), authz.Allowed{}, m.log)
	h := func(l authz.Level, f http.HandlerFunc) http.Handler {
		return human(authz.RequireJSON(m.level(l, f)))
	}
	mux.Handle("GET /tailguard", human(http.HandlerFunc(m.page)))
	mux.HandleFunc("GET /tailguard/static/tailguard.js", m.script)
	mux.Handle("GET /tailguard/state.json", h(authz.LevelView, m.state))
	mux.Handle("POST /tailguard/nodes/{name}/approve", h(authz.LevelAdmin, m.approve))
	mux.Handle("POST /tailguard/nodes/{name}/unapprove", h(authz.LevelAdmin, m.unapprove))
	mux.Handle("DELETE /tailguard/nodes/{name}", h(authz.LevelAdmin, m.deleteNode))
	mux.Handle("POST /tailguard/peers", h(authz.LevelOperate, m.addPeer))
	mux.Handle("POST /tailguard/peers/{id}/revoke", h(authz.LevelOperate, m.revoke))
	mux.Handle("POST /tailguard/peers/{id}/rotate", h(authz.LevelOperate, m.rotate))
	mux.Handle("POST /tailguard/peers/{id}/extend", h(authz.LevelOperate, m.extend))
	// The node's endpoint: the tag and the node name come from WhoIs, never from the request.
	mux.Handle("POST /tailguard/v1/pull", authz.RequireJSON(http.HandlerFunc(m.pull)))
}

// level checks the exact level of a route. The admin listener's Authorizer checks it too; this
// keeps the module
// safe when it is served without one (tests, a future listener).
func (m *Module) level(l authz.Level, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authz.Can(
			authz.LoginFrom(r.Context()),
			authz.P(authz.FeatureEnroll, l),
			authz.Allowed{},
		) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func detail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"detail": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	if err := dec.Decode(dst); err != nil {
		detail(w, http.StatusBadRequest, "the body is not valid JSON")
		return false
	}
	return true
}

func (m *Module) storeFail(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		detail(w, http.StatusNotFound, "not found")
		return
	}
	m.log.Error("tailguard store", "err", err)
	detail(w, http.StatusInternalServerError, "the store failed")
}

// stateView is the body of GET /tailguard/state.json.
type stateView struct {
	Tag      string     `json:"tag"`
	PeerDays int        `json:"peer_days"`
	MaxDays  int        `json:"max_days"`
	Nodes    []nodeView `json:"nodes"`
	Peers    []peerView `json:"peers"`
}

type nodeView struct {
	Node
	Fingerprint string `json:"fingerprint"`
	KeyChanged  bool   `json:"key_changed"`
	Stale       bool   `json:"stale"`
}

type peerView struct {
	Peer
	Active        bool  `json:"active"`
	LastHandshake int64 `json:"last_handshake"`
}

func (m *Module) state(w http.ResponseWriter, r *http.Request) {
	nodes, err := m.st.Nodes(r.Context())
	if err != nil {
		m.storeFail(w, err)
		return
	}
	peers, err := m.st.Peers(r.Context(), "")
	if err != nil {
		m.storeFail(w, err)
		return
	}
	now := m.now()
	hs := map[string]int64{}
	v := stateView{
		Tag:      m.s.Tag,
		PeerDays: m.s.PeerDays,
		MaxDays:  m.s.MaxDays,
		Nodes:    []nodeView{},
		Peers:    []peerView{},
	}
	for _, n := range nodes {
		for _, p := range n.Report.Peers {
			hs[n.Name+"|"+p.PublicKey] = p.LastHandshake
		}
		v.Nodes = append(
			v.Nodes,
			nodeView{Node: n, Fingerprint: Fingerprint(n.ReportedKey), KeyChanged: n.KeyChanged(),
				Stale: now.Sub(n.LastPull) > m.s.StaleAfter},
		)
	}
	for _, p := range peers {
		v.Peers = append(
			v.Peers,
			peerView{Peer: p, Active: p.Active(now), LastHandshake: hs[p.Node+"|"+p.PublicKey]},
		)
	}
	writeJSON(w, http.StatusOK, v)
}

// --- nodes ---

type approveIn struct {
	Key      string `json:"key"` // the reported key the operator compared with the node
	Endpoint string `json:"endpoint"`
	Network  string `json:"network"`
	DNS      string `json:"dns"`
}

func (in approveIn) check() error {
	if !ValidKey(in.Key) {
		return errors.New("key must be the WireGuard public key that the node reported")
	}
	host, port, err := net.SplitHostPort(in.Endpoint)
	if p, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || p < 1 ||
		p > 65535 ||
		strings.ContainsFunc(
			host,
			func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' },
		) {
		return errors.New("endpoint must be host:port, the address that clients connect to")
	}
	pfx, err := netip.ParsePrefix(in.Network)
	if err != nil || pfx != pfx.Masked() || hostCount(pfx) < 1 {
		return errors.New("network must be a CIDR with room for clients, for example 10.66.0.0/24")
	}
	if in.DNS != "" {
		for _, d := range strings.Split(in.DNS, ",") {
			if _, err := netip.ParseAddr(strings.TrimSpace(d)); err != nil {
				return errors.New("dns must be empty or a comma-separated list of addresses")
			}
		}
	}
	return nil
}

func (m *Module) approve(w http.ResponseWriter, r *http.Request) {
	var in approveIn
	if !readJSON(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		detail(w, http.StatusBadRequest, err.Error())
		return
	}
	name := r.PathValue("name")
	if err := m.st.Approve(r.Context(), name, in.Key, in.Endpoint, in.Network, in.DNS); err != nil {
		if errors.Is(err, ErrNotFound) {
			detail(
				w,
				http.StatusConflict,
				"the node is unknown, or it reports another key now: compare the key again",
			)
			return
		}
		m.storeFail(w, err)
		return
	}
	m.record(
		authz.LoginFrom(r.Context()),
		"tailguard.node.approve",
		fmt.Sprintf(
			"node=%s key=%s endpoint=%s network=%s",
			name,
			Fingerprint(in.Key),
			in.Endpoint,
			in.Network,
		),
	)
	writeJSON(w, http.StatusOK, map[string]string{"state": NodeApproved})
}

func (m *Module) unapprove(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := m.st.Unapprove(r.Context(), name); err != nil {
		m.storeFail(w, err)
		return
	}
	m.record(authz.LoginFrom(r.Context()), "tailguard.node.unapprove", "node="+name)
	writeJSON(w, http.StatusOK, map[string]string{"state": NodePending})
}

func (m *Module) deleteNode(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	peers, err := m.st.Peers(r.Context(), name)
	if err != nil {
		m.storeFail(w, err)
		return
	}
	for _, p := range peers {
		if p.Active(m.now()) {
			detail(w, http.StatusConflict, "the node has active peers: revoke them first")
			return
		}
	}
	if err := m.st.DeleteNode(r.Context(), name); err != nil {
		m.storeFail(w, err)
		return
	}
	m.record(authz.LoginFrom(r.Context()), "tailguard.node.delete", "node="+name)
	w.WriteHeader(http.StatusNoContent)
}

// --- peers ---

type peerIn struct {
	Node      string `json:"node"`
	Name      string `json:"name"`
	Owner     string `json:"owner"`
	Days      int    `json:"days"`
	PublicKey string `json:"public_key"` // empty: a derived key (the default)
}

func validName(s string) bool {
	return s != "" && len(s) <= 64 && !strings.ContainsFunc(s, unicode.IsControl)
}

func (m *Module) days(n int) (int, error) {
	if n == 0 {
		return m.s.PeerDays, nil
	}
	if n < 1 || n > m.s.MaxDays {
		return 0, fmt.Errorf("days must be from 1 to %d", m.s.MaxDays)
	}
	return n, nil
}

// idBytes is the length of a random peer ID in bytes (16 hex characters).
const idBytes = 8

func newID() string {
	b := make([]byte, idBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// approvedNode returns the node when a client configuration can be made for it.
func (m *Module) approvedNode(w http.ResponseWriter, r *http.Request, name string) (Node, bool) {
	n, err := m.st.Node(r.Context(), name)
	switch {
	case errors.Is(err, ErrNotFound):
		detail(w, http.StatusNotFound, "unknown node: it appears after its first pull")
		return Node{}, false
	case err != nil:
		m.storeFail(w, err)
		return Node{}, false
	case n.State != NodeApproved:
		detail(w, http.StatusConflict, "the node is not approved")
		return Node{}, false
	}
	return n, true
}

// keysFor gives the public key of a peer at epoch, and the private key when it is derived (""
// otherwise).
func (m *Module) keysFor(p Peer, clientKey string) (pub, priv string, err error) {
	if p.Kind == KindClient {
		return clientKey, "", nil
	}
	if priv, err = DerivePrivateKey(m.s.Key, p.Node, p.ID, p.Epoch); err != nil {
		return "", "", err
	}
	pub, err = PublicKey(priv)
	return pub, priv, err
}

// checkPeerIn validates the request to add a peer and returns its validity in days. It writes the
// error answer itself.
func (m *Module) checkPeerIn(w http.ResponseWriter, in peerIn) (int, bool) {
	if !validName(in.Name) || !validName(in.Owner) {
		detail(w, http.StatusBadRequest,
			"name and owner must be 1 to 64 characters with no control characters")
		return 0, false
	}
	if in.PublicKey != "" && !ValidKey(in.PublicKey) {
		detail(w, http.StatusBadRequest,
			"public_key must be a WireGuard public key (44 characters of base64)")
		return 0, false
	}
	days, err := m.days(in.Days)
	if err != nil {
		detail(w, http.StatusBadRequest, err.Error())
		return 0, false
	}
	return days, true
}

func (m *Module) addPeer(w http.ResponseWriter, r *http.Request) {
	var in peerIn
	if !readJSON(w, r, &in) {
		return
	}
	actor := authz.LoginFrom(r.Context())
	if in.Owner == "" {
		in.Owner = actor
	}
	days, ok := m.checkPeerIn(w, in)
	if !ok {
		return
	}
	n, ok := m.approvedNode(w, r, in.Node)
	if !ok {
		return
	}
	now := m.now().UTC().Truncate(time.Second)
	p := Peer{
		ID:      newID(),
		Node:    n.Name,
		Name:    in.Name,
		Owner:   in.Owner,
		Kind:    KindDerived,
		Epoch:   1,
		Created: now,
		Expires: now.AddDate(0, 0, days),
	}
	if in.PublicKey != "" {
		p.Kind = KindClient
	}
	var priv string
	var err error
	if p.PublicKey, priv, err = m.keysFor(p, in.PublicKey); err != nil {
		m.storeFail(w, err)
		return
	}
	pfx, _ := netip.ParsePrefix(n.Network)
	p, err = m.st.AddPeer(
		r.Context(),
		p,
		func(used []string) (string, error) { return nextAddress(pfx, used) },
	)
	if err != nil {
		if errors.Is(err, errFull) {
			detail(w, http.StatusConflict, "the network of the node has no free address")
			return
		}
		m.storeFail(w, err)
		return
	}
	m.record(
		actor,
		"tailguard.peer.add",
		fmt.Sprintf("peer=%s node=%s name=%q owner=%q kind=%s expires=%s",
			p.ID, p.Node, p.Name, p.Owner, p.Kind, p.Expires.Format(time.RFC3339)),
	)
	m.writeConfig(w, http.StatusCreated, n, p, priv)
}

// writeConfig answers with the peer and its client configuration. Only the answers of add and
// rotate carry it, so
// the configuration of an epoch is given one time; a lost one needs a rotate.
func (m *Module) writeConfig(w http.ResponseWriter, status int, n Node, p Peer, priv string) {
	psk, err := DerivePresharedKey(m.s.Key, p.Node, p.ID, p.Epoch)
	if err != nil {
		m.storeFail(w, err)
		return
	}
	writeJSON(w, status, map[string]any{"peer": p, "config": ClientConfig(n, p, priv, psk)})
}

// ClientConfig is the wg-quick configuration of one client. priv is empty for a client key: the
// client puts in
// its own private key.
func ClientConfig(n Node, p Peer, priv, psk string) string {
	var b strings.Builder
	b.WriteString("[Interface]\n")
	if priv != "" {
		b.WriteString("PrivateKey = " + priv + "\n")
	} else {
		b.WriteString("# PrivateKey = <the private key that belongs to " + p.PublicKey + ">\n")
	}
	b.WriteString("Address = " + p.Address + "\n")
	if n.DNS != "" {
		b.WriteString("DNS = " + n.DNS + "\n")
	}
	b.WriteString("\n[Peer]\n")
	b.WriteString("PublicKey = " + n.ApprovedKey + "\n")
	b.WriteString("PresharedKey = " + psk + "\n")
	b.WriteString("Endpoint = " + n.Endpoint + "\n")
	b.WriteString("AllowedIPs = 0.0.0.0/0, ::/0\n")
	b.WriteString("PersistentKeepalive = 25\n")
	return b.String()
}

func (m *Module) activePeer(w http.ResponseWriter, r *http.Request, id string) (Peer, bool) {
	p, err := m.st.Peer(r.Context(), id)
	if err != nil {
		m.storeFail(w, err)
		return Peer{}, false
	}
	if !p.Revoked.IsZero() {
		detail(w, http.StatusConflict, "the peer is revoked")
		return Peer{}, false
	}
	return p, true
}

func (m *Module) revoke(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := m.st.Revoke(r.Context(), id, m.now()); err != nil {
		m.storeFail(w, err)
		return
	}
	m.record(authz.LoginFrom(r.Context()), "tailguard.peer.revoke", "peer="+id)
	writeJSON(w, http.StatusOK, map[string]string{"state": "revoked"})
}

func (m *Module) rotate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PublicKey string `json:"public_key"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, ok := m.activePeer(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if p.Kind == KindClient && !ValidKey(in.PublicKey) {
		detail(
			w,
			http.StatusBadRequest,
			"this peer uses its own key: public_key must be its new WireGuard public key",
		)
		return
	}
	if p.Kind == KindDerived && in.PublicKey != "" {
		detail(w, http.StatusBadRequest, "this peer uses a derived key: send no public_key")
		return
	}
	n, ok := m.approvedNode(w, r, p.Node)
	if !ok {
		return
	}
	p.Epoch++
	pub, priv, err := m.keysFor(p, in.PublicKey)
	if err != nil {
		m.storeFail(w, err)
		return
	}
	p.PublicKey = pub
	if err := m.st.Rotate(r.Context(), p.ID, p.Epoch, pub); err != nil {
		m.storeFail(w, err)
		return
	}
	m.record(
		authz.LoginFrom(r.Context()),
		"tailguard.peer.rotate",
		fmt.Sprintf("peer=%s epoch=%d", p.ID, p.Epoch),
	)
	m.writeConfig(w, http.StatusOK, n, p, priv)
}

func (m *Module) extend(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Days int `json:"days"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	days, err := m.days(in.Days)
	if err != nil {
		detail(w, http.StatusBadRequest, err.Error())
		return
	}
	p, ok := m.activePeer(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	exp := m.now().UTC().Truncate(time.Second).AddDate(0, 0, days)
	if err := m.st.Extend(r.Context(), p.ID, exp); err != nil {
		m.storeFail(w, err)
		return
	}
	m.record(authz.LoginFrom(r.Context()), "tailguard.peer.extend",
		fmt.Sprintf("peer=%s expires=%s", p.ID, exp.Format(time.RFC3339)))
	writeJSON(w, http.StatusOK, map[string]any{"expires": exp})
}

// --- addresses ---

var errFull = errors.New("no free address")

// maxHostBits caps the client address count of a network at 2^16.
const maxHostBits = 16

// reservedAddrs are the network address and the first host (the server), which no client gets.
const reservedAddrs = 2

// hostCount is how many client addresses pfx holds: all but the network address, the first host
// (the server) and,
// for IPv4, the broadcast address. Capped at 65536.
func hostCount(pfx netip.Prefix) int {
	free := pfx.Addr().BitLen() - pfx.Bits()
	if free > maxHostBits {
		return 1 << maxHostBits
	}
	n := 1<<free - reservedAddrs
	if pfx.Addr().Is4() {
		n--
	}
	return max(n, 0)
}

// nextAddress gives the first address of pfx that no peer in used has, after the server address.
func nextAddress(pfx netip.Prefix, used []string) (string, error) {
	taken := map[netip.Addr]bool{}
	for _, u := range used {
		if a, err := netip.ParsePrefix(u); err == nil {
			taken[a.Addr()] = true
		}
	}
	a := pfx.Addr().Next().Next()
	bits := a.BitLen()
	for range hostCount(pfx) {
		if !taken[a] {
			return netip.PrefixFrom(a, bits).String(), nil
		}
		a = a.Next()
	}
	return "", errFull
}
