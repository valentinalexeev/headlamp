package tailguard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/authz"
	"github.com/valentinalexeev/headlamp/apps/node-control/internal/core"
)

const (
	adminIP  = "100.64.0.1"
	viewIP   = "100.64.0.2"
	tg1IP    = "100.64.0.10"
	tg2IP    = "100.64.0.11"
	otherIP  = "100.64.0.12"
	errIP    = "100.64.0.13"
	serverK1 = "hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTmo="
	serverK2 = "3p7bfXt9wbTTW2HC7OQ1Nz+DQ8hbeGdNrfx+FG+IK08="
)

type rig struct {
	t   *testing.T
	h   http.Handler
	mod *Module
	now time.Time
	log *bytes.Buffer
}

type auditRec struct{ actions []string }

func (a *auditRec) Audit(actor, action, detail string) error {
	a.actions = append(a.actions, actor+" "+action+" "+detail)
	return nil
}
func (a *auditRec) AuditLog(int) ([]core.AuditEntry, error) { return nil, nil }

func setPolicy(t *testing.T) {
	t.Helper()
	p, err := authz.NewPolicy(authz.Config{Grants: []authz.Grant{
		{Subject: "alice@example.com", Roles: []string{"owner"}},
		{Subject: "vic@example.com", Roles: []string{"viewer"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	old := authz.SetDefault(p)
	t.Cleanup(func() { authz.SetDefault(old) })
}

// moduleKey is the ENROLL_SECRET_KEY of the test module. It is built at run time so that no key
// literal is in
// the source.
var moduleKey = []byte(strings.Repeat("k", 32))

func testEnv(dir string, extra map[string]string) core.Env {
	m := map[string]string{
		"TAILGUARD_DB":         filepath.Join(dir, "tg.db"),
		"ENROLL_SECRET_KEY":    string(moduleKey),
		"ENROLL_ALLOWED_HOSTS": "node-control",
	}
	for k, v := range extra {
		m[k] = v
	}
	return core.MapEnv(m)
}

func newRig(t *testing.T) (*rig, *auditRec) {
	t.Helper()
	setPolicy(t)
	audit := &auditRec{}
	tn := authz.NewFakeTailnet(map[string]authz.Who{
		adminIP: {Login: "alice@example.com"},
		viewIP:  {Login: "vic@example.com"},
		tg1IP:   {Login: "tagged-devices", Tags: []string{"tag:tailguard"}, Node: "tg1"},
		tg2IP:   {Login: "tagged-devices", Tags: []string{"tag:tailguard"}, Node: "tg2"},
		otherIP: {Login: "tagged-devices", Tags: []string{"tag:exit"}, Node: "exit-1"},
		errIP:   {Err: errors.New("boom")},
	})
	r := &rig{t: t, now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), log: &bytes.Buffer{}}
	mod := New(testEnv(t.TempDir(), nil), WithAudit(func() core.AuditLog { return audit })).(*Module)
	mod.now = func() time.Time { return r.now }
	mux := core.NewMux()
	if err := mod.Register(&core.Routes{Admin: mux, Env: testEnv(t.TempDir(), nil), Tailnet: tn,
		Log: slog.New(slog.NewTextHandler(r.log, nil))}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mod.Stop(context.Background()) })
	r.h, r.mod = mux, mod
	return r, audit
}

type resp struct {
	code int
	body []byte
}

func (r *rig) do(method, path, from string, body any) resp {
	r.t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = from + ":5000"
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return resp{w.Code, w.Body.Bytes()}
}

func (r *rig) pull(from, key string) (int, PullAnswer) {
	r.t.Helper()
	res := r.do(http.MethodPost, "/tailguard/v1/pull", from, map[string]any{
		"server_public_key": key, "exit_node": "exit-1", "egress": map[string]any{"ok": true, "checked": 1},
	})
	var a PullAnswer
	if res.code == http.StatusOK || res.code == http.StatusConflict {
		if err := json.Unmarshal(res.body, &a); err != nil {
			r.t.Fatalf("pull answer: %v: %s", err, res.body)
		}
	}
	return res.code, a
}

func (r *rig) approve(node, key string) {
	r.t.Helper()
	res := r.do(http.MethodPost, "/tailguard/nodes/"+node+"/approve", adminIP, map[string]any{
		"key": key, "endpoint": "vpn.example.com:51820", "network": "10.66.0.0/24", "dns": "10.66.0.1"})
	if res.code != http.StatusOK {
		r.t.Fatalf("approve: %d %s", res.code, res.body)
	}
}

type addAnswer struct {
	Peer   Peer   `json:"peer"`
	Config string `json:"config"`
}

func (r *rig) add(body map[string]any) (int, addAnswer) {
	r.t.Helper()
	res := r.do(http.MethodPost, "/tailguard/peers", adminIP, body)
	var a addAnswer
	if res.code == http.StatusCreated || res.code == http.StatusOK {
		if err := json.Unmarshal(res.body, &a); err != nil {
			r.t.Fatal(err)
		}
	}
	return res.code, a
}

func TestOffByDefault(t *testing.T) {
	mod := New(core.MapEnv(nil))
	mux := core.NewMux()
	if err := mod.Register(&core.Routes{Admin: mux, Env: core.MapEnv(nil)}); err != nil {
		t.Fatal(err)
	}
	if len(mux.Patterns()) != 0 {
		t.Fatalf("routes without TAILGUARD_DB: %v", mux.Patterns())
	}
}

func TestEveryRouteHasAPermission(t *testing.T) {
	r, _ := newRig(t)
	mux := core.NewMux()
	r.mod.register(mux)
	for _, p := range mux.Patterns() {
		if _, ok := authz.Routes[p]; !ok {
			t.Errorf("route %q is not in authz.Routes", p)
		}
	}
	if authz.Routes["POST /tailguard/v1/pull"].Kind != authz.KindMachine {
		t.Error("the pull route must be a machine route")
	}
}

func TestSettingsErrors(t *testing.T) {
	for _, extra := range []map[string]string{
		{"ENROLL_SECRET_KEY": "short"},
		{"TAILGUARD_TAG": "tailguard"},
		{"TAILGUARD_PEER_DAYS": "400"},
		{"TAILGUARD_STALE_AFTER": "5s"},
	} {
		if _, err := SettingsFromEnv(testEnv(t.TempDir(), extra)); err == nil {
			t.Errorf("%v accepted", extra)
		}
	}
}

func TestPullNeedsTagAndApproval(t *testing.T) {
	r, audit := newRig(t)
	// A tagged node other than a tailguard node, a WhoIs error and a human all get 403.
	for _, from := range []string{otherIP, errIP, adminIP} {
		if code, _ := r.pull(from, serverK1); code != http.StatusForbidden {
			t.Fatalf("pull from %s: %d", from, code)
		}
	}
	// First pull: the node is pending and gets no peers.
	code, a := r.pull(tg1IP, serverK1)
	if code != http.StatusConflict || a.State != NodePending || a.Peers != nil {
		t.Fatalf("first pull: %d %+v", code, a)
	}
	// An approval of another key than the reported one fails.
	res := r.do(http.MethodPost, "/tailguard/nodes/tg1/approve", adminIP, map[string]any{
		"key": serverK2, "endpoint": "vpn.example.com:51820", "network": "10.66.0.0/24"})
	if res.code != http.StatusConflict {
		t.Fatalf("approve of another key: %d", res.code)
	}
	r.approve("tg1", serverK1)
	if code, a := r.pull(tg1IP, serverK1); code != http.StatusOK || a.State != NodeApproved ||
		len(a.Peers) != 0 {
		t.Fatalf("approved pull: %d %+v", code, a)
	}
	// A changed server key needs approval again.
	code, a = r.pull(tg1IP, serverK2)
	if code != http.StatusConflict || !a.KeyChanged {
		t.Fatalf("changed key: %d %+v", code, a)
	}
	if len(audit.actions) == 0 || !strings.Contains(audit.actions[0], "tailguard.node.approve") {
		t.Fatalf("audit = %v", audit.actions)
	}
}

func TestEnrolRevokeAndExpire(t *testing.T) {
	r, audit := newRig(t)
	r.pull(tg1IP, serverK1)
	r.pull(tg2IP, serverK2)
	r.approve("tg1", serverK1)
	r.approve("tg2", serverK2)

	code, a := r.add(map[string]any{"node": "tg1", "name": "router", "days": 1})
	if code != http.StatusCreated {
		t.Fatalf("add: %d", code)
	}
	p := a.Peer
	if p.Kind != KindDerived || p.Address != "10.66.0.2/32" || p.Owner != "alice@example.com" ||
		p.Epoch != 1 {
		t.Fatalf("peer = %+v", p)
	}
	priv, _ := DerivePrivateKey(moduleKey, "tg1", p.ID, 1)
	pub, _ := PublicKey(priv)
	if pub != p.PublicKey || !strings.Contains(a.Config, "PrivateKey = "+priv) ||
		!strings.Contains(
			a.Config,
			"PublicKey = "+serverK1,
		) || !strings.Contains(a.Config, "Endpoint = vpn.example.com:51820") {
		t.Fatalf("config = %q", a.Config)
	}
	// The private key is never in the store or the state view.
	if res := r.do(http.MethodGet, "/tailguard/state.json", viewIP, nil); res.code != http.StatusOK ||
		bytes.Contains(res.body, []byte(priv)) {
		t.Fatalf(
			"state.json: %d, has private key: %v",
			res.code,
			bytes.Contains(res.body, []byte(priv)),
		)
	}

	// tg1 gets the peer; tg2 does not.
	_, got := r.pull(tg1IP, serverK1)
	if len(got.Peers) != 1 || got.Peers[0].PublicKey != pub ||
		got.Peers[0].AllowedIPs[0] != "10.66.0.2/32" ||
		got.Peers[0].Expires != p.Expires.Unix() {
		t.Fatalf("tg1 peers = %+v", got.Peers)
	}
	if _, got := r.pull(tg2IP, serverK2); len(got.Peers) != 0 {
		t.Fatalf("tg2 got the peer of tg1: %+v", got.Peers)
	}

	// A client key: no private key in the config (only a comment that names the public key).
	ck := "3p7bfXt9wbTTW2HC7OQ1Nz+DQ8hbeGdNrfx+FG+IK08="
	code, b := r.add(map[string]any{"node": "tg1", "name": "phone", "public_key": ck})
	if code != http.StatusCreated || b.Peer.Kind != KindClient || b.Peer.PublicKey != ck ||
		strings.Contains("\n"+b.Config, "\nPrivateKey = ") ||
		b.Peer.Address != "10.66.0.3/32" {
		t.Fatalf("client key peer: %d %+v %q", code, b.Peer, b.Config)
	}

	// Revoke: gone from the next pull.
	if res := r.do(http.MethodPost, "/tailguard/peers/"+b.Peer.ID+"/revoke", adminIP, map[string]any{}); res.code != http.StatusOK {
		t.Fatalf("revoke: %d", res.code)
	}
	_, got = r.pull(tg1IP, serverK1)
	if len(got.Peers) != 1 || got.Peers[0].PublicKey != pub {
		t.Fatalf("after revoke: %+v", got.Peers)
	}

	// Rotate: a new key at epoch 2.
	res := r.do(http.MethodPost, "/tailguard/peers/"+p.ID+"/rotate", adminIP, map[string]any{})
	var rot addAnswer
	_ = json.Unmarshal(res.body, &rot)
	if res.code != http.StatusOK || rot.Peer.Epoch != 2 || rot.Peer.PublicKey == pub {
		t.Fatalf("rotate: %d %+v", res.code, rot.Peer)
	}

	// Expired: not in the pull.
	r.now = r.now.AddDate(0, 0, 2)
	if _, got := r.pull(tg1IP, serverK1); len(got.Peers) != 0 {
		t.Fatalf("expired peer still sent: %+v", got.Peers)
	}
	for _, want := range []string{"tailguard.peer.add", "tailguard.peer.revoke", "tailguard.peer.rotate"} {
		found := false
		for _, a := range audit.actions {
			found = found || strings.Contains(a, want)
		}
		if !found {
			t.Errorf("no audit entry %s", want)
		}
	}
}

func TestPermissions(t *testing.T) {
	r, _ := newRig(t)
	r.pull(tg1IP, serverK1)
	if res := r.do(http.MethodGet, "/tailguard/state.json", viewIP, nil); res.code != http.StatusOK {
		t.Fatalf("viewer state: %d", res.code)
	}
	if res := r.do(http.MethodPost, "/tailguard/nodes/tg1/approve", viewIP, map[string]any{
		"key": serverK1, "endpoint": "vpn.example.com:51820", "network": "10.66.0.0/24"}); res.code != http.StatusForbidden {
		t.Fatalf("viewer approve: %d", res.code)
	}
	if res := r.do(http.MethodPost, "/tailguard/peers", viewIP, map[string]any{"node": "tg1", "name": "x"}); res.code != http.StatusForbidden {
		t.Fatalf("viewer add: %d", res.code)
	}
	if res := r.do(http.MethodGet, "/tailguard/state.json", tg1IP, nil); res.code != http.StatusForbidden {
		t.Fatalf("node reads state: %d", res.code)
	}
	if res := r.do(http.MethodPost, "/tailguard/peers", adminIP, map[string]any{"node": "tg1", "name": "x"}); res.code != http.StatusConflict {
		t.Fatalf("add to a pending node: %d", res.code)
	}
}

func TestAttention(t *testing.T) {
	r, _ := newRig(t)
	items, _, err := r.mod.Attention(context.Background(), "alice@example.com")
	if err != nil || len(items) != 0 {
		t.Fatalf("no nodes: %v %v", items, err)
	}
	r.pull(tg1IP, serverK1)
	items, _, _ = r.mod.Attention(context.Background(), "alice@example.com")
	if len(items) != 1 || !strings.Contains(items[0].Title, "waits for approval") {
		t.Fatalf("pending: %+v", items)
	}
	r.approve("tg1", serverK1)
	r.pull(tg1IP, serverK1)
	if items, _, _ = r.mod.Attention(context.Background(), "alice@example.com"); len(items) != 0 {
		t.Fatalf("healthy: %+v", items)
	}
	r.now = r.now.Add(time.Hour)
	items, _, _ = r.mod.Attention(context.Background(), "alice@example.com")
	if len(items) != 1 || !strings.Contains(items[0].Title, "has not pulled") {
		t.Fatalf("stale: %+v", items)
	}
	if _, _, err := r.mod.Attention(context.Background(), "nobody@example.com"); !errors.Is(
		err,
		core.ErrNotVisible,
	) {
		t.Fatalf("not visible: %v", err)
	}
}

var (
	_ core.AttentionSource = (*Module)(nil)
	_ core.Stopper         = (*Module)(nil)
	_ core.NodeNamer       = (*authz.FakeTailnet)(nil)
	_ core.NodeNamer       = (*core.Local)(nil)
)
