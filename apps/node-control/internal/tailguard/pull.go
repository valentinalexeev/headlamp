package tailguard

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/authz"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
)

// PullRequest is the body a node sends to POST /tailguard/v1/pull.
type PullRequest struct {
	ServerPublicKey string `json:"server_public_key"`
	Report
}

// PullPeer is one peer in the answer: everything the node needs for `wg set`, and the expiry the
// agent enforces
// also when node-control is not reachable.
type PullPeer struct {
	PublicKey    string   `json:"public_key"`
	PresharedKey string   `json:"preshared_key"`
	AllowedIPs   []string `json:"allowed_ips"`
	Expires      int64    `json:"expires"` // Unix seconds
}

// PullAnswer is the answer to an approved node. A node that is not approved gets 409 with State and
// KeyChanged,
// and keeps the peer set it has.
type PullAnswer struct {
	State      string     `json:"state"`
	KeyChanged bool       `json:"key_changed,omitempty"`
	Now        int64      `json:"now"`
	Peers      []PullPeer `json:"peers"`
}

// pull serves the peer set of the calling node. The node is known by WhoIs only: it must carry the
// tailguard tag,
// and its node name selects its peers. No other key type is ever in the answer (#395).
func (m *Module) pull(w http.ResponseWriter, r *http.Request) {
	name, tags, err := m.tn.(core.NodeNamer).WhoIsNode(r.Context(), r.RemoteAddr)
	switch {
	case err != nil:
		m.log.Warn("tailguard pull refused", "reason", "whois_error")
		w.WriteHeader(http.StatusForbidden)
		return
	case !slices.Contains(tags, m.s.Tag):
		m.log.Warn("tailguard pull refused", "reason", "tag_missing")
		w.WriteHeader(http.StatusForbidden)
		return
	case name == "" || len(name) > 63:
		m.log.Warn("tailguard pull refused", "reason", "no_node_name")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var in PullRequest
	if !readJSON(w, r, &in) {
		return
	}
	if !ValidKey(in.ServerPublicKey) {
		detail(
			w,
			http.StatusBadRequest,
			"server_public_key must be the WireGuard public key of the server",
		)
		return
	}
	now := m.now().UTC()
	n, err := m.st.RecordPull(r.Context(), name, in.ServerPublicKey, clean(in.Report), now)
	if err != nil {
		m.storeFail(w, err)
		return
	}
	if n.State != NodeApproved {
		writeJSON(
			w,
			http.StatusConflict,
			PullAnswer{State: n.State, KeyChanged: n.KeyChanged(), Now: now.Unix()},
		)
		return
	}
	peers, err := m.st.Peers(r.Context(), name)
	if err != nil {
		m.storeFail(w, err)
		return
	}
	out := PullAnswer{State: n.State, Now: now.Unix(), Peers: []PullPeer{}}
	for _, p := range peers {
		if !p.Active(now) {
			continue
		}
		psk, err := DerivePresharedKey(m.s.Key, p.Node, p.ID, p.Epoch)
		if err != nil {
			m.storeFail(w, err)
			return
		}
		out.Peers = append(out.Peers, PullPeer{PublicKey: p.PublicKey, PresharedKey: psk,
			AllowedIPs: []string{p.Address}, Expires: p.Expires.Unix()})
	}
	writeJSON(w, http.StatusOK, out)
}

// clean bounds the report of a node before it is stored: it is data from another machine.
func clean(r Report) Report {
	cut := func(s string) string {
		s = strings.Map(func(c rune) rune {
			if unicode.IsControl(c) {
				return -1
			}
			return c
		}, s)
		if len(s) > maxReportStrings {
			s = s[:maxReportStrings]
		}
		return s
	}
	out := Report{ExitNode: cut(r.ExitNode), Version: cut(r.Version),
		Egress: EgressReport{
			OK:      r.Egress.OK,
			Error:   cut(r.Egress.Error),
			Checked: r.Egress.Checked,
		}}
	for _, p := range r.Peers {
		if len(out.Peers) == maxReportPeers {
			break
		}
		if ValidKey(p.PublicKey) {
			out.Peers = append(out.Peers, p)
		}
	}
	return out
}

// Attention reports nodes that wait for approval, nodes whose key changed, nodes that stopped
// pulling and nodes whose egress check fails. Only who holds enroll.view sees it. The strings the
// node reported are not repeated.
func (m *Module) Attention(
	ctx context.Context,
	login string,
) ([]core.AttentionItem, []core.SystemLine, error) {
	if m.st == nil {
		return nil, nil, nil
	}
	if !authz.Can(login, authz.P(authz.FeatureEnroll, authz.LevelView), authz.Allowed{}) {
		return nil, nil, core.ErrNotVisible
	}
	nodes, err := m.st.Nodes(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("tailguard store: %w", err)
	}
	now := m.now()
	line := core.SystemLine{Name: "WireGuard peers", Path: "/tailguard", State: "ok",
		Summary: fmt.Sprintf("%d %s", len(nodes), plural(len(nodes), "node", "nodes"))}
	if len(nodes) == 0 {
		// Nothing to act on: a node appears after its first pull.
		line.Summary = "No tailguard node has pulled yet"
	}
	var items []core.AttentionItem
	for _, n := range nodes {
		it := core.AttentionItem{
			ID:          "tailguard-" + n.Name,
			Source:      "tailguard",
			Level:       core.LevelWaiting,
			ActionLabel: "Open WireGuard peers",
			ActionPath:  "/tailguard",
			Since:       n.LastPull,
		}
		name := "tailguard node " + n.Name
		switch {
		case n.KeyChanged():
			it.Title, it.AckKey = name+" reports a new server key", it.ID+"|key|"+n.ReportedKey
			it.Detail = "It gets no peer changes until you compare the key and approve it again."
		case n.State == NodePending:
			it.Title, it.AckKey = name+" waits for approval", it.ID+"|pending|"+n.ReportedKey
			it.Detail = "Compare its key with `wg show wg0 public-key` on the node, " +
				"then approve it."
		case now.Sub(n.LastPull) > m.s.StaleAfter:
			ago := now.Sub(n.LastPull).Round(time.Minute).String()
			it.Title, it.AckKey = name+" has not pulled for "+ago, it.ID+"|stale"
			it.Detail = "Peer changes do not reach it. " +
				"Expired peers are still removed by its agent."
		case n.Report.Egress.Checked != 0 && !n.Report.Egress.OK:
			it.Title, it.AckKey = name+" has no egress through its exit node", it.ID+"|egress"
			it.Detail = "Its WireGuard clients cannot reach the internet. Its report has the error."
		case n.Report.ExitNode == "":
			it.Title, it.AckKey = name+" has no exit node selected", it.ID+"|exit"
			it.Detail = "Its WireGuard clients cannot reach the internet."
		default:
			continue
		}
		items = append(items, it)
	}
	if len(items) > 0 {
		line.State = "waiting"
	}
	return items, []core.SystemLine{line}, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
