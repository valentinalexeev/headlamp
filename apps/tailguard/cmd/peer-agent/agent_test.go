package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func key(b byte) string {
	k := make([]byte, 32)
	for i := range k {
		k[i] = b
	}
	return base64.StdEncoding.EncodeToString(k)
}

// fakeWG is an interface in memory. failRemove makes Remove of that key fail.
type fakeWG struct {
	mu         sync.Mutex
	peers      map[string]Peer
	sets       int
	failRemove string
}

func newFakeWG() *fakeWG { return &fakeWG{peers: map[string]Peer{}} }

func (f *fakeWG) PublicKey(context.Context) (string, error) { return key('S'), nil }
func (f *fakeWG) Handshakes(context.Context) (map[string]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	hs := map[string]int64{}
	for k := range f.peers {
		hs[k] = 1700000000
	}
	return hs, nil
}
func (f *fakeWG) Set(_ context.Context, p Peer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.peers[p.PublicKey] = p
	f.sets++
	return nil
}
func (f *fakeWG) Remove(_ context.Context, k string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if k == f.failRemove {
		return errors.New("remove failed")
	}
	delete(f.peers, k)
	return nil
}
func (f *fakeWG) has(k string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.peers[k]
	return ok
}

// fakeServer is node-control's pull endpoint.
type fakeServer struct {
	mu     sync.Mutex
	status int
	peers  []Peer
	last   map[string]any
}

func (s *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method != http.MethodPost || r.URL.Path != "/tailguard/v1/pull" || r.Header.Get("Content-Type") != "application/json" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	b, _ := io.ReadAll(r.Body)
	s.last = map[string]any{}
	_ = json.Unmarshal(b, &s.last)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(s.status)
	if s.status == http.StatusConflict {
		_, _ = w.Write([]byte(`{"state":"pending"}`))
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"state": "approved", "peers": s.peers})
}

func (s *fakeServer) set(status int, peers ...Peer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.peers = status, append([]Peer{}, peers...)
}

type rig struct {
	t     *testing.T
	wg    *fakeWG
	srv   *fakeServer
	hs    *httptest.Server
	state string
	now   time.Time
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, wg: newFakeWG(), srv: &fakeServer{status: http.StatusOK},
		state: filepath.Join(t.TempDir(), "peers.json"), now: time.Unix(1800000000, 0)}
	r.hs = httptest.NewServer(r.srv)
	t.Cleanup(r.hs.Close)
	return r
}

func (r *rig) agent() *Agent {
	a, err := NewAgent(Config{URL: r.hs.URL, Interval: time.Minute, MaxBack: 10 * time.Minute, Expiry: time.Second,
		StatePath: r.state, Version: "test"}, r.wg, r.hs.Client(),
		func(context.Context) Status { return Status{ExitNode: "exit-1", Egress: Egress{OK: true, Checked: 1}} },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		r.t.Fatal(err)
	}
	a.now = func() time.Time { return r.now }
	return a
}

func peer(b byte, expires time.Time) Peer {
	return Peer{PublicKey: key(b), PresharedKey: key(b + 1), AllowedIPs: []string{"10.66.0.2/32"}, Expires: expires.Unix()}
}

func TestPullAppliesAndRevokeRemoves(t *testing.T) {
	r := newRig(t)
	a := r.agent()
	p1, p2 := peer('a', r.now.Add(time.Hour)), peer('c', r.now.Add(time.Hour))
	r.wg.peers[key('h')] = Peer{PublicKey: key('h')} // written by hand in wg0.conf
	r.srv.set(http.StatusOK, p1, p2)
	if err := a.Pull(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !r.wg.has(p1.PublicKey) || !r.wg.has(p2.PublicKey) {
		t.Fatal("peers not set")
	}
	if r.srv.last["server_public_key"] != key('S') || r.srv.last["exit_node"] != "exit-1" {
		t.Fatalf("report = %v", r.srv.last)
	}
	sets := r.wg.sets
	r.srv.set(http.StatusOK, p1) // p2 revoked
	if err := a.Pull(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.wg.has(p2.PublicKey) || !r.wg.has(p1.PublicKey) {
		t.Fatal("revoked peer not removed in one pull")
	}
	if r.wg.sets != sets {
		t.Fatal("an unchanged peer was set again")
	}
	if !r.wg.has(key('h')) {
		t.Fatal("a peer written by hand was removed")
	}
}

func TestExpiryWithoutNodeControl(t *testing.T) {
	r := newRig(t)
	a := r.agent()
	short, long := peer('a', r.now.Add(time.Minute)), peer('c', r.now.Add(time.Hour))
	r.srv.set(http.StatusOK, short, long)
	if err := a.Pull(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.hs.Close() // node-control is down
	r.now = r.now.Add(2 * time.Minute)
	if err := a.Pull(context.Background()); err == nil {
		t.Fatal("pull to a closed server did not fail")
	}
	if !r.wg.has(short.PublicKey) {
		t.Fatal("a failed pull changed the peer set")
	}
	if err := a.Expire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.wg.has(short.PublicKey) || !r.wg.has(long.PublicKey) {
		t.Fatal("expired peer not removed while node-control is down")
	}
	// The state file no longer holds it, so a restart does not bring it back.
	wg2 := newFakeWG()
	r.wg = wg2
	a2 := r.agent()
	if err := a2.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if wg2.has(short.PublicKey) || !wg2.has(long.PublicKey) {
		t.Fatal("restore after restart is wrong")
	}
}

func TestPendingKeepsPeers(t *testing.T) {
	r := newRig(t)
	a := r.agent()
	p := peer('a', r.now.Add(time.Hour))
	r.srv.set(http.StatusOK, p)
	if err := a.Pull(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.srv.set(http.StatusConflict)
	if err := a.Pull(context.Background()); !errors.Is(err, errPending) {
		t.Fatalf("err = %v", err)
	}
	if !r.wg.has(p.PublicKey) {
		t.Fatal("a pending answer removed peers")
	}
}

func TestForbiddenKeepsPeers(t *testing.T) {
	r := newRig(t)
	a := r.agent()
	p := peer('a', r.now.Add(time.Hour))
	r.srv.set(http.StatusOK, p)
	_ = a.Pull(context.Background())
	r.srv.set(http.StatusForbidden)
	if err := a.Pull(context.Background()); err == nil {
		t.Fatal("403 is not an error")
	}
	if !r.wg.has(p.PublicKey) {
		t.Fatal("403 removed peers")
	}
}

func TestInvalidPeerRejectsAnswer(t *testing.T) {
	r := newRig(t)
	a := r.agent()
	bad := peer('a', r.now.Add(time.Hour))
	bad.AllowedIPs = []string{"10.0.0.2/32 remove"}
	r.srv.set(http.StatusOK, peer('c', r.now.Add(time.Hour)), bad)
	if err := a.Pull(context.Background()); err == nil {
		t.Fatal("invalid peer accepted")
	}
	if len(r.wg.peers) != 0 {
		t.Fatal("a rejected answer changed the interface")
	}
}

func TestFailedRemoveIsRetried(t *testing.T) {
	r := newRig(t)
	a := r.agent()
	p := peer('a', r.now.Add(time.Hour))
	r.srv.set(http.StatusOK, p)
	_ = a.Pull(context.Background())
	r.wg.failRemove = p.PublicKey
	r.srv.set(http.StatusOK)
	if err := a.Pull(context.Background()); err == nil {
		t.Fatal("failed remove not reported")
	}
	r.wg.failRemove = ""
	if err := a.Pull(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.wg.has(p.PublicKey) {
		t.Fatal("failed remove not retried")
	}
}

func TestStateFileMode(t *testing.T) {
	r := newRig(t)
	a := r.agent()
	r.srv.set(http.StatusOK, peer('a', r.now.Add(time.Hour)))
	_ = a.Pull(context.Background())
	fi, err := os.Stat(r.state)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("state mode %v", fi.Mode().Perm())
	}
}

func TestBackoff(t *testing.T) {
	a := &Agent{cfg: Config{Interval: time.Minute, MaxBack: 10 * time.Minute}}
	for f, want := range map[int]time.Duration{0: time.Minute, 1: 2 * time.Minute, 3: 8 * time.Minute, 9: 10 * time.Minute} {
		got := a.next(f)
		if got < want*8/10 || got > want*12/10 {
			t.Errorf("next(%d) = %v, want about %v", f, got, want)
		}
	}
}

func TestParseDump(t *testing.T) {
	out := "priv\tpub\t51820\toff\n" + key('a') + "\t(none)\t203.0.113.5:4000\t10.66.0.2/32\t1700000000\t1\t2\toff\n" +
		key('c') + "\t(none)\t(none)\t10.66.0.3/32\t0\t0\t0\toff\n"
	hs, err := parseDump(out)
	if err != nil || hs[key('a')] != 1700000000 || hs[key('c')] != 0 || len(hs) != 2 {
		t.Fatalf("hs = %v, err = %v", hs, err)
	}
}

func TestExitNodeFrom(t *testing.T) {
	js := `{"Peer":{"a":{"DNSName":"other.example.com.","ExitNode":false},"b":{"DNSName":"exit-2.example.com.","HostName":"h","ExitNode":true}}}`
	if got := exitNodeFrom([]byte(js)); got != "exit-2" {
		t.Fatalf("got %q", got)
	}
	if got := exitNodeFrom([]byte(`{"Peer":{}}`)); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestConfigFromEnv(t *testing.T) {
	env := map[string]string{"TG_PEERS_URL": "http://node-control/"}
	cfg, iface, _, _, err := configFromEnv(func(k string) string { return env[k] })
	if err != nil || cfg.URL != "http://node-control" || cfg.Interval != time.Minute || iface != "wg0" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	for _, bad := range []map[string]string{{}, {"TG_PEERS_URL": "ftp://x"}, {"TG_PEERS_URL": "http://u:p@x"},
		{"TG_PEERS_URL": "http://x", "TG_PEERS_INTERVAL": "1s"}} {
		if _, _, _, _, err := configFromEnv(func(k string) string { return bad[k] }); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
