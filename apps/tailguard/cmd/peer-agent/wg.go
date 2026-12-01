package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// WG is the part of wg(8) the agent uses. The real one runs the wg binary; tests use a fake.
type WG interface {
	// PublicKey is the public key of the WireGuard server.
	PublicKey(ctx context.Context) (string, error)
	// Handshakes maps the public key of each peer to its latest handshake in Unix seconds
	// (0: never).
	Handshakes(ctx context.Context) (map[string]int64, error)
	// Set adds or updates one peer.
	Set(ctx context.Context, p Peer) error
	// Remove removes one peer. Removing a peer that is not there is not an error.
	Remove(ctx context.Context, publicKey string) error
}

// wgCmd runs `wg` on one interface.
type wgCmd struct {
	iface string
	bin   string
}

const (
	wgTimeout  = 10 * time.Second
	maxErrText = 200 // bytes of wg stderr kept in an error
	dumpFields = 5   // fields of a peer line of `wg show dump` up to the latest handshake
)

func (w wgCmd) run(ctx context.Context, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, wgTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, w.bin, args...) //nolint:gosec // the wg binary, fixed arguments
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	if err := cmd.Run(); err != nil {
		// stderr of wg never holds a key; cut it anyway.
		msg := strings.TrimSpace(errb.String())
		if len(msg) > maxErrText {
			msg = msg[:maxErrText]
		}
		return "", fmt.Errorf("wg %s: %w: %s", args[0], err, msg)
	}
	return out.String(), nil
}

func (w wgCmd) PublicKey(ctx context.Context) (string, error) {
	out, err := w.run(ctx, "", "show", w.iface, "public-key")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Handshakes reads `wg show <iface> dump`: the first line is the interface, then one
// tab-separated line per peer: public key, preshared key, endpoint, allowed ips, latest
// handshake, rx, tx, keepalive.
func (w wgCmd) Handshakes(ctx context.Context) (map[string]int64, error) {
	out, err := w.run(ctx, "", "show", w.iface, "dump")
	if err != nil {
		return nil, err
	}
	return parseDump(out)
}

func parseDump(out string) (map[string]int64, error) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return nil, errors.New("wg show dump: no interface line")
	}
	hs := map[string]int64{}
	for _, l := range lines[1:] {
		f := strings.Split(l, "\t")
		if len(f) < dumpFields {
			continue
		}
		t, _ := strconv.ParseInt(f[dumpFields-1], 10, 64)
		hs[f[0]] = t
	}
	return hs, nil
}

// Set gives the preshared key on stdin, so it is never in the arguments (ps) or in a file.
func (w wgCmd) Set(ctx context.Context, p Peer) error {
	_, err := w.run(ctx, p.PresharedKey+"\n", "set", w.iface, "peer", p.PublicKey,
		"preshared-key", "/dev/stdin", "allowed-ips", strings.Join(p.AllowedIPs, ","))
	return err
}

func (w wgCmd) Remove(ctx context.Context, publicKey string) error {
	_, err := w.run(ctx, "", "set", w.iface, "peer", publicKey, "remove")
	return err
}
