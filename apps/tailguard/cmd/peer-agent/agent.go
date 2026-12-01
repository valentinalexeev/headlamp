package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Peer is one managed WireGuard peer, as node-control sends it.
type Peer struct {
	PublicKey    string   `json:"public_key"`
	PresharedKey string   `json:"preshared_key"`
	AllowedIPs   []string `json:"allowed_ips"`
	Expires      int64    `json:"expires"` // Unix seconds
}

func (p Peer) expired(now time.Time) bool { return now.Unix() >= p.Expires }

// Limits for a peer from the network.
const (
	stateMode       = 0o600 // the peer state file holds public keys only, but stays private
	keyLen          = 32    // bytes of a WireGuard key
	maxAllowedIPs   = 8
	maxAllowedIPLen = 50
)

// valid checks a peer from the network before it reaches wg(8).
func (p Peer) valid() bool {
	if !validKey(p.PublicKey) || !validKey(p.PresharedKey) {
		return false
	}
	if len(p.AllowedIPs) == 0 || len(p.AllowedIPs) > maxAllowedIPs {
		return false
	}
	for _, a := range p.AllowedIPs {
		if a == "" || len(a) > maxAllowedIPLen || strings.ContainsAny(a, " \t\n,") {
			return false
		}
	}
	return true
}

func validKey(s string) bool {
	b, err := base64.StdEncoding.DecodeString(s)
	return err == nil && len(b) == keyLen
}

// state is what the agent keeps on disk: the managed peers with their expiry, so that it can
// restore them after a restart and remove expired peers while node-control is not reachable.
type state struct {
	Peers []Peer `json:"peers"`
}

// Status is what the agent reports with each pull.
type Status struct {
	ExitNode string
	Egress   Egress
}

// Egress is the result of the last egress check through the exit node.
type Egress struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Checked int64  `json:"checked"`
}

// Config is the agent configuration.
type Config struct {
	URL       string        // base URL of node-control on the tailnet
	Interval  time.Duration // between pulls
	MaxBack   time.Duration // the longest wait after failed pulls
	Expiry    time.Duration // between expiry checks
	StatePath string
	Version   string
}

// Agent pulls the peer set of this node from node-control and applies it to the WireGuard
// interface. It manages only the peers it added: peers written by hand in wg0.conf are never
// changed.
type Agent struct {
	cfg    Config
	wg     WG
	hc     *http.Client
	status func(ctx context.Context) Status
	log    *slog.Logger
	now    func() time.Time

	mu sync.Mutex
	st state
	// public key -> what was set (keys and addresses), since this process started
	applied map[string]string
}

// NewAgent loads the state file. A missing file is an empty state; an unreadable one is an error,
// because the agent must not forget peers it has to remove.
func NewAgent(
	cfg Config, wg WG, hc *http.Client, status func(context.Context) Status, log *slog.Logger,
) (*Agent, error) {
	a := &Agent{
		cfg: cfg, wg: wg, hc: hc, status: status, log: log, now: time.Now,
		applied: map[string]string{},
	}
	b, err := os.ReadFile(cfg.StatePath) //nolint:gosec // the agent's own state path
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("read state: %w", err)
	default:
		if err := json.Unmarshal(b, &a.st); err != nil {
			return nil, fmt.Errorf("read state %s: %w", cfg.StatePath, err)
		}
	}
	return a, nil
}

func (a *Agent) save() error {
	b, err := json.Marshal(a.st)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(a.cfg.StatePath), ".peers-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(stateMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), a.cfg.StatePath)
}

// apply makes the interface hold exactly the unexpired peers of desired, among the peers the
// agent manages (old, the managed set before). It keeps going after one failed peer and returns
// the first error, and the managed set after it: the desired peers, and the old ones that are
// still on the interface because their removal failed (the next run tries again).
func (a *Agent) apply(ctx context.Context, old, desired []Peer) ([]Peer, error) {
	now := a.now()
	keep := map[string]bool{}
	var first error
	note := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	for _, p := range desired {
		if p.expired(now) {
			continue
		}
		keep[p.PublicKey] = true
		sig := p.PresharedKey + "|" + strings.Join(p.AllowedIPs, ",")
		if a.applied[p.PublicKey] == sig {
			continue
		}
		if err := a.wg.Set(ctx, p); err != nil {
			note(err)
			continue
		}
		a.applied[p.PublicKey] = sig
		a.log.Info("peer set", "peer", short(p.PublicKey),
			"allowed_ips", strings.Join(p.AllowedIPs, ","))
	}
	managed := unexpired(desired, now)
	for _, p := range old {
		if keep[p.PublicKey] {
			continue
		}
		if err := a.wg.Remove(ctx, p.PublicKey); err != nil {
			note(err)
			managed = append(managed, p)
			continue
		}
		delete(a.applied, p.PublicKey)
		reason := "removed"
		if p.expired(now) {
			reason = "expired"
		}
		a.log.Info("peer removed", "peer", short(p.PublicKey), "reason", reason)
	}
	return managed, first
}

// unexpired is the peers of ps that have not expired at now.
func unexpired(ps []Peer, now time.Time) []Peer {
	return slices.DeleteFunc(slices.Clone(ps), func(p Peer) bool { return p.expired(now) })
}

// Restore applies the saved peer set after a start, so that the peers come back after a restart
// of wg0 before node-control answers.
func (a *Agent) Restore(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.expireLocked(ctx, true)
}

// Expire removes the expired peers. It needs no node-control.
func (a *Agent) Expire(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.expireLocked(ctx, false)
}

func (a *Agent) expireLocked(ctx context.Context, force bool) error {
	keep := unexpired(a.st.Peers, a.now())
	if !force && len(keep) == len(a.st.Peers) {
		return nil
	}
	var err error
	a.st.Peers, err = a.apply(ctx, a.st.Peers, keep)
	if serr := a.save(); err == nil {
		err = serr
	}
	return err
}

// errPending means node-control has not approved this node (or its changed key) yet.
var errPending = errors.New("node-control has not approved this node")

const (
	maxAnswer   = 4 << 20
	pullTimeout = 30 * time.Second
	// jitter of the pull interval: a factor in [jitterLow, jitterLow+jitterRange)
	jitterLow   = -0.2
	jitterRange = 0.4
)

// Pull sends the status, gets the peer set and applies it. On any error the peer set stays as it
// is.
func (a *Agent) Pull(ctx context.Context) error {
	pub, err := a.wg.PublicKey(ctx)
	if err != nil {
		return err
	}
	hs, err := a.wg.Handshakes(ctx)
	if err != nil {
		return err
	}
	st := a.status(ctx)
	a.mu.Lock()
	var report []map[string]any
	for _, p := range a.st.Peers {
		report = append(report, map[string]any{
			"public_key": p.PublicKey, "last_handshake": hs[p.PublicKey],
		})
	}
	a.mu.Unlock()
	body, err := json.Marshal(map[string]any{
		"server_public_key": pub, "exit_node": st.ExitNode, "egress": st.Egress, "peers": report,
		"version": a.cfg.Version,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, pullTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.URL+"/tailguard/v1/pull",
		bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		return fmt.Errorf("pull: %w", err)
	}
	defer resp.Body.Close()
	var ans struct {
		State      string `json:"state"`
		KeyChanged bool   `json:"key_changed"`
		Peers      []Peer `json:"peers"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer))
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusConflict:
		_ = dec.Decode(&ans)
		a.log.Warn("not approved: the peer set stays as it is", "state", ans.State,
			"key_changed", ans.KeyChanged, "server_public_key", pub)
		return errPending
	default:
		return fmt.Errorf("pull: node-control answered %d", resp.StatusCode)
	}
	if err := dec.Decode(&ans); err != nil || ans.Peers == nil {
		return errors.New("pull: the answer has no peer set")
	}
	for _, p := range ans.Peers {
		if !p.valid() {
			return errors.New("pull: the answer has a peer that is not valid")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.st.Peers, err = a.apply(ctx, a.st.Peers, ans.Peers)
	if serr := a.save(); err == nil {
		err = serr
	}
	return err
}

// next is the wait before the next pull: the interval with up to 20% jitter either way, and after
// failures the interval doubled for each one, up to MaxBack.
func (a *Agent) next(failures int) time.Duration {
	d := a.cfg.Interval
	for i := 0; i < failures && d < a.cfg.MaxBack; i++ {
		d *= 2
	}
	d = min(d, max(a.cfg.MaxBack, a.cfg.Interval))
	//nolint:gosec // jitter only, not security relevant
	j := time.Duration((jitterLow + rand.Float64()*jitterRange) * float64(d))
	return d + j
}

// Run restores the saved peers, then pulls on a timer and checks expiry on another, until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	if err := a.Restore(ctx); err != nil {
		a.log.Error("restore", "err", err)
	}
	pull := time.NewTimer(0)
	exp := time.NewTicker(a.cfg.Expiry)
	defer pull.Stop()
	defer exp.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-exp.C:
			if err := a.Expire(ctx); err != nil {
				a.log.Error("expiry", "err", err)
			}
		case <-pull.C:
			switch err := a.Pull(ctx); {
			case err == nil:
				failures = 0
			case errors.Is(err, errPending):
				failures = 0
			default:
				failures++
				a.log.Error("pull", "err", err, "failures", failures)
			}
			pull.Reset(a.next(failures))
		}
	}
}

// shortKey is how many characters of a key the log shows.
const shortKey = 8

func short(k string) string {
	if len(k) > shortKey {
		return k[:shortKey]
	}
	return k
}
