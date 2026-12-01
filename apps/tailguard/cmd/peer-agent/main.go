// Command tailguard-peer-agent keeps the WireGuard peers of a tailguard node in step with
// node-control (#393).
//
// It runs as a sidecar in the network namespace of the tailguard container. On a timer (with
// jitter, and backoff after failures) it posts the server public key and a status report to
// node-control over the tailnet, gets the peer set of this node, and applies it with `wg set`.
// node-control never connects to the node. The managed peers and their expiry are kept in a state
// file, so expired peers are removed also while node-control is not reachable, and the peers come
// back after a restart.
//
// Environment:
//
//	TG_PEERS_URL       base URL of node-control on the tailnet (required),
//	                   for example http://node-control
//	TG_PEERS_INTERVAL  time between pulls (default 60s)
//	TG_PEERS_MAX_BACKOFF  the longest wait after failed pulls (default 10m)
//	TG_PEERS_EXPIRY_CHECK time between expiry checks (default 30s)
//	TG_PEERS_STATE     state file (default /var/lib/tailguard-peers/peers.json)
//	TG_PEERS_IFACE     WireGuard interface (default wg0)
//	TG_PEERS_PROBE     URL of the egress check through the exit node; "off" for none
//	                   (default https://connectivitycheck.gstatic.com/generate_204)
//	TS_SOCKET_PATH     socket of the tailscaled of tailguard (default /tmp/tailscaled.sock)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// version is set at build time.
var version = "dev"

const (
	exitUsage        = 64 // EX_USAGE: the configuration is not valid
	minInterval      = 5 * time.Second
	minExpiryCheck   = time.Second
	tailscaleTimeout = 10 * time.Second
	probeTimeout     = 10 * time.Second
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, iface, probe, sock, err := configFromEnv(os.Getenv)
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(exitUsage)
	}
	hc := &http.Client{
		Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	status := func(ctx context.Context) Status {
		return Status{ExitNode: exitNode(ctx, sock), Egress: checkEgress(ctx, probe)}
	}
	a, err := NewAgent(cfg, wgCmd{iface: iface, bin: "wg"}, hc, status, log)
	if err != nil {
		log.Error("start", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("tailguard peer agent", "version", version, "url", cfg.URL, "interface", iface,
		"interval", cfg.Interval)
	a.Run(ctx)
}

func configFromEnv(getenv func(string) string) (cfg Config, iface, probe, sock string, err error) {
	def := func(k, d string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return d
	}
	dur := func(k, d string, least time.Duration) (time.Duration, error) {
		v, err := time.ParseDuration(def(k, d))
		if err != nil || v < least {
			return 0, fmt.Errorf("%s must be a duration of at least %s", k, least)
		}
		return v, nil
	}
	raw := strings.TrimRight(strings.TrimSpace(getenv("TG_PEERS_URL")), "/")
	u, perr := url.Parse(raw)
	if raw == "" || perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil {
		return cfg, "", "", "", errors.New(
			"TG_PEERS_URL must be the http(s) base URL of node-control on the tailnet")
	}
	cfg = Config{
		URL: raw, StatePath: def("TG_PEERS_STATE", "/var/lib/tailguard-peers/peers.json"),
		Version: version,
	}
	if cfg.Interval, err = dur("TG_PEERS_INTERVAL", "60s", minInterval); err != nil {
		return
	}
	if cfg.MaxBack, err = dur("TG_PEERS_MAX_BACKOFF", "10m", cfg.Interval); err != nil {
		return
	}
	if cfg.Expiry, err = dur("TG_PEERS_EXPIRY_CHECK", "30s", minExpiryCheck); err != nil {
		return
	}
	iface = def("TG_PEERS_IFACE", "wg0")
	probe = def("TG_PEERS_PROBE", "https://connectivitycheck.gstatic.com/generate_204")
	sock = def("TS_SOCKET_PATH", "/tmp/tailscaled.sock")
	return cfg, iface, probe, sock, nil
}

// exitNode is the name of the selected exit node, from `tailscale status --json` ("" when none is
// selected or tailscale does not answer).
func exitNode(ctx context.Context, sock string) string {
	ctx, cancel := context.WithTimeout(ctx, tailscaleTimeout)
	defer cancel()
	//nolint:gosec // fixed binary; the socket path comes from the operator's env
	out, err := exec.CommandContext(ctx, "tailscale", "--socket="+sock, "status", "--json").Output()
	if err != nil {
		return ""
	}
	return exitNodeFrom(out)
}

func exitNodeFrom(statusJSON []byte) string {
	var st struct {
		Peer map[string]struct {
			DNSName  string
			HostName string
			ExitNode bool
		}
	}
	if json.Unmarshal(statusJSON, &st) != nil {
		return ""
	}
	for _, p := range st.Peer {
		if !p.ExitNode {
			continue
		}
		if name, _, _ := strings.Cut(p.DNSName, "."); name != "" {
			return name
		}
		return p.HostName
	}
	return ""
}

// checkEgress fetches the probe URL. The agent shares the network namespace of tailguard, so the
// request leaves through the exit node like the traffic of the peers.
func checkEgress(ctx context.Context, probe string) Egress {
	if probe == "off" {
		return Egress{}
	}
	e := Egress{Checked: time.Now().Unix()}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probe, nil)
	if err != nil {
		e.Error = "bad probe URL"
		return e
	}
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		e.Error = "no answer"
		return e
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		e.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return e
	}
	e.OK = true
	return e
}
