// Package pathcheck is a lab test of the bridge path check of the ingress-agent (#411, #412). It runs the pinned
// headscale (HEADSCALE_VERSION) with its embedded DERP server and STUN, a file server on the same host for the
// transfer, a reference host, and a bridge container with the real ingress-agent. Then it puts one network fault
// at a time on the path, with nftables, iptables, tc or a resolver that gives a wrong answer, and checks the class
// of two runs in a row:
//
//	none                                       ok
//	drop TCP to the control host               ip-blocked
//	drop the ClientHello with the control name sni-blocked
//	drop UDP 3478                              udp-blocked
//	tc rate limit on the central side only     throttled
//	stop the transfer after the first bytes    stalled
//	a wrong DNS answer                         dns-tampered
//
// Then it gives the recorded /v1/pathcheck answers to TestPathcheckLab of node-control, which checks the Attention
// item that the overview shows for each (critical for the classes that cut a bridge off).
//
// nftables has no string match, so the ClientHello fault uses the iptables string match (xt_string): the host
// kernel must have it. It needs Docker; without it the test is skipped. Run: cd tests/e2e && go test ./pathcheck -v
package pathcheck

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	hsConfig  = "/etc/headscale/config.yaml"
	blobBytes = 1 << 20
	// The shaping of both file servers when no fault is on, so that the transfer time is set by the rate and not by
	// the noise of a fast local bridge: the reference and the central transfer then have the same rate.
	baseRate = "40mbit"
	// The central rate of the throttle fault: ten times slower than baseRate, more than the factor 4 of the check.
	slowRate = "4mbit"
	// The stall fault lets this many bytes from the central file server through, then drops the rest.
	stallAfter = 128 << 10
	runTimeout = 4 * time.Minute
)

// cmdTimeout bounds one docker command: a hung exec fails the test with its output instead of the whole run.
const cmdTimeout = 3 * time.Minute

func run(args ...string) (string, error) {
	var out, errb bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		return strings.TrimSpace(out.String() + errb.String()), fmt.Errorf("docker %s: %w", args[0], err)
	}
	return strings.TrimSpace(out.String()), nil
}

func must(t *testing.T, args ...string) string {
	t.Helper()
	out, err := run(args...)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return out
}

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func pin(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(), name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func waitFor(d time.Duration, f func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second) {
		if f() {
			return true
		}
	}
	return f()
}

func write(t *testing.T, path, s string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
}

func pemBlock(typ string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der})
}

// writeCert writes one self-signed RSA certificate for names to dir/tls.crt and its key to dir/tls.key. The
// agent trusts it through INGRESS_PATHCHECK_CA.
func writeCert(t *testing.T, dir string, names ...string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "tls.crt"), string(pemBlock("CERTIFICATE", der)), 0o644)
	// 0644: the test key of throwaway containers, read by the headscale user in its container.
	write(t, filepath.Join(dir, "tls.key"), string(pemBlock("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key))), 0o644)
}

// lab is the running lab: the container names, the addresses and the names of the two hosts.
type lab struct {
	t       *testing.T
	hs      string // headscale, on the control host
	files   string // the central file server, in the network namespace of headscale
	ref     string // the reference host
	edge    string // the bridge, with the ingress-agent
	central string // the name of the control host
	refName string
	hsIP    string
	refIP   string
	out     string // where the /v1/pathcheck answers go, for node-control
}

// view is the part of the /v1/pathcheck answer that the test reads.
type view struct {
	Class   string `json:"class"`
	Streak  int    `json:"streak"`
	History []struct {
		Class string `json:"c"`
	} `json:"history"`
	Last json.RawMessage `json:"last"`
}

// fault is one network fault and the class that the path check must give for it.
type fault struct {
	name  string
	class string
	// edgeNft is a ruleset for the table inet lab on the bridge (%[1]s: the central address).
	edgeNft string
	// edgeIpt is an iptables rule for the chain LAB on the bridge (%[1]s: the central address, %[2]s: its name).
	edgeIpt string
	// centralRate replaces baseRate on the central side.
	centralRate string
	// wrongDNS makes the resolver of the bridge answer the reference address for the central name.
	wrongDNS bool
}

var faults = []fault{
	{name: "none", class: "ok"},
	{name: "drop TCP to the control host", class: "ip-blocked",
		edgeNft: `chain out { type filter hook output priority 0; policy accept; ip daddr %[1]s meta l4proto tcp drop; }`},
	{name: "drop the ClientHello with the control host name", class: "sni-blocked",
		edgeIpt: `-p tcp -d %[1]s --dport 443 -m string --algo bm --string %[2]s -j DROP`},
	{name: "drop UDP 3478", class: "udp-blocked",
		edgeNft: `chain out { type filter hook output priority 0; policy accept; ip daddr %[1]s udp dport 3478 drop; }`},
	{name: "rate limit on the central side", class: "throttled", centralRate: slowRate},
	{name: "stop the transfer after the first bytes", class: "stalled",
		edgeNft: `chain in { type filter hook input priority 0; policy accept; ` +
			`ip saddr %[1]s tcp sport 8443 quota over ` + fmt.Sprint(stallAfter) + ` bytes drop; }`},
	{name: "a wrong DNS answer", class: "dns-tampered", wrongDNS: true},
}

// shape sets a tbf rate on eth0 of a container with NET_ADMIN.
func (l *lab) shape(container, rate string) {
	l.t.Helper()
	must(l.t, "exec", container, "tc", "qdisc", "replace", "dev", "eth0", "root", "tbf", "rate", rate,
		"burst", "32kb", "latency", "400ms")
}

// apply removes every fault, then puts f on the path. It runs before each run: the quota of the stall fault
// counts once.
func (l *lab) apply(f fault) {
	l.t.Helper()
	must(l.t, "exec", l.edge, "sh", "-c", "nft delete table inet lab 2>/dev/null; iptables -F LAB")
	l.shape(l.files, baseRate)
	must(l.t, "exec", l.edge, "sh", "/lab/dns.sh")
	switch {
	case f.edgeNft != "":
		rules := "table inet lab {\n" + fmt.Sprintf(f.edgeNft, l.hsIP) + "\n}\n"
		ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "docker", "exec", "-i", l.edge, "nft", "-f", "-")
		cmd.Stdin = strings.NewReader(rules)
		if out, err := cmd.CombinedOutput(); err != nil {
			l.t.Fatalf("nft: %v: %s\n%s", err, out, rules)
		}
	case f.edgeIpt != "":
		args := append([]string{"exec", l.edge, "iptables", "-A", "LAB"},
			strings.Fields(fmt.Sprintf(f.edgeIpt, l.hsIP, l.central))...)
		if out, err := run(args...); err != nil {
			l.t.Fatalf("iptables (the string match needs xt_string in the host kernel): %v: %s", err, out)
		}
	case f.centralRate != "":
		l.shape(l.files, f.centralRate)
	case f.wrongDNS:
		must(l.t, "exec", l.edge, "sh", "/lab/dns.sh", l.central+","+l.refIP)
	}
}

// pathcheck reads GET /v1/pathcheck of the agent; ok is false while the agent does not answer.
func (l *lab) pathcheck() (view, []byte, bool) {
	out, err := run("exec", l.edge, "sh", "-c",
		`curl -sf -H "Authorization: Bearer $(cat /lab/token)" http://127.0.0.1:9000/v1/pathcheck`)
	var v view
	if err != nil || json.Unmarshal([]byte(out), &v) != nil {
		return v, nil, false
	}
	return v, []byte(out), true
}

// once starts the agent, waits for the one check that it runs at start, stops the agent and returns the answer.
// The state file stays, so the next start continues the streak.
func (l *lab) once(want int) (view, []byte) {
	l.t.Helper()
	must(l.t, "exec", "-d", l.edge, "sh", "/lab/agent.sh")
	var v view
	var raw []byte
	done := waitFor(runTimeout, func() bool {
		var ok bool
		v, raw, ok = l.pathcheck()
		return ok && len(v.History) == want
	})
	_, _ = run("exec", l.edge, "pkill", "-x", "ingress-agent")
	if !waitFor(20*time.Second, func() bool {
		_, err := run("exec", l.edge, "pgrep", "-x", "ingress-agent")
		return err != nil
	}) {
		l.t.Fatal("the agent did not stop")
	}
	if !done {
		logs, _ := run("exec", l.edge, "cat", "/run/agent.log")
		l.t.Fatalf("no check in %s (history %d, want %d):\n%s", runTimeout, len(v.History), want, logs)
	}
	return v, raw
}

func (l *lab) save(class string, n int, raw []byte) {
	l.t.Helper()
	write(l.t, filepath.Join(l.out, fmt.Sprintf("%s.%d.json", class, n)), string(raw), 0o644)
}

func TestBridgePathFaults(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker is not available")
	}
	hsv := pin(t, "HEADSCALE_VERSION")
	id := fmt.Sprintf("pathcheck-%d", time.Now().UnixNano()%1e6)
	l := &lab{t: t, hs: id + "-hs", files: id + "-files", ref: id + "-ref", edge: id + "-edge",
		central: "central." + id + ".test", refName: "ref." + id + ".test", out: t.TempDir()}
	network, img := id+"-net", id+"-lab"
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", l.edge, l.files, l.ref, l.hs).Run()
		_ = exec.Command("docker", "network", "rm", network).Run()
		_ = exec.Command("docker", "image", "rm", "-f", img).Run()
	})

	// One image for the bridge and the file servers: the agent from this tree, and the tools of the faults.
	dir := t.TempDir()
	write(t, filepath.Join(dir, "Dockerfile"), `FROM golang:1.27-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOFLAGS=-mod=mod go build -trimpath -o /ingress-agent ./cmd/ingress-agent
FROM alpine:3.24
RUN apk add --no-cache nftables iptables iproute2 iproute2-tc dnsmasq curl python3
COPY --from=build /ingress-agent /usr/local/bin/ingress-agent
`, 0o644)
	must(t, "build", "-q", "-t", img, "-f", filepath.Join(dir, "Dockerfile"),
		filepath.Join(repoRoot(), "apps", "ingress-agent"))

	// The lab files, mounted read-only at /lab (bridge and file servers) and /etc/headscale (headscale).
	writeCert(t, dir, l.central, l.refName)
	tok := make([]byte, 16)
	if _, err := rand.Read(tok); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "token"), hex.EncodeToString(tok), 0o644)
	blob := make([]byte, blobBytes)
	if _, err := rand.Read(blob); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "www"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "www", "probe.bin"), string(blob), 0o644)
	// The file server: HTTPS, GET and HEAD of /lab/www. The handshake runs in the thread of the request, so a
	// client that the fault holds does not block the others.
	write(t, filepath.Join(dir, "files.py"), `import functools, http.server, ssl, sys
class H(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a):
        pass
srv = http.server.ThreadingHTTPServer(("0.0.0.0", int(sys.argv[1])), functools.partial(H, directory="/lab/www"))
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain("/lab/tls.crt", "/lab/tls.key")
srv.socket = ctx.wrap_socket(srv.socket, server_side=True, do_handshake_on_connect=False)
srv.serve_forever()
`, 0o644)
	// The resolver of the bridge: dnsmasq in front of the Docker DNS. With an argument NAME,ADDR it answers ADDR
	// for NAME (and no IPv6 address), as a resolver on the path that gives a wrong answer.
	write(t, filepath.Join(dir, "dns.sh"), `set -eu
[ -f /run/dnsmasq.pid ] && kill "$(cat /run/dnsmasq.pid)" 2>/dev/null || :
while pgrep -x dnsmasq >/dev/null; do sleep 0.1; done
set -- ${1:+--host-record=$1}
dnsmasq --no-resolv --no-hosts --server=127.0.0.11 --listen-address=127.0.0.1 --bind-interfaces \
  --cache-size=0 --pid-file=/run/dnsmasq.pid "$@"
`, 0o644)
	// The agent with the path check on and a stub xray. The check runs once at start; the test then stops it.
	write(t, filepath.Join(dir, "agent.sh"), `set -eu
mkdir -p /run/x /var/lib/agent
printf '#!/bin/sh\nexit 0\n' > /run/x/xray && chmod +x /run/x/xray
echo '{"inbounds":[{"tag":"reality-in","settings":{"clients":[]}}],"outbounds":[{"tag":"via-exit","protocol":"socks"}],"routing":{"rules":[]}}' > /run/x/base.json
AGENT_TOKEN=$(cat /lab/token)
export AGENT_TOKEN XRAY_BIN=/run/x/xray XRAY_BASE_CONFIG=/run/x/base.json XRAY_CONFIG=/run/x/config.json \
  XRAY_RESTART_CMD=true AGENT_LISTEN=127.0.0.1:9000 AGENT_STATE_DIR=/var/lib/agent \
  INGRESS_NAME=b1 INGRESS_HOST=b1.example.com INGRESS_PUBLIC_KEY=K INGRESS_SHORT_ID=0a \
  INGRESS_PATHCHECK_TARGET=`+l.central+` INGRESS_PATHCHECK_ADDRS="$(cat /lab/central-ip)" \
  INGRESS_PATHCHECK_CA=/lab/tls.crt INGRESS_PATHCHECK_BLOB_URL=https://`+l.central+`:8443/probe.bin \
  INGRESS_PATHCHECK_REF_URL=https://`+l.refName+`/probe.bin INGRESS_PATHCHECK_BLOB_BYTES=`+fmt.Sprint(blobBytes)+` \
  INGRESS_PATHCHECK_BLOB_EVERY=1 INGRESS_PATHCHECK_DAILY_BYTES=1073741824 INGRESS_PATHCHECK_INTERVAL=1h
exec ingress-agent >/run/agent.log 2>&1
`, 0o644)
	write(t, filepath.Join(dir, "policy.json"), `{"acls":[{"action":"accept","src":["*"],"dst":["*:*"]}]}`, 0o644)
	write(t, filepath.Join(dir, "config.yaml"), `server_url: https://`+l.central+`
listen_addr: 0.0.0.0:443
tls_cert_path: /etc/headscale/tls.crt
tls_key_path: /etc/headscale/tls.key
metrics_listen_addr: 127.0.0.1:9090
grpc_listen_addr: 127.0.0.1:50443
noise:
  private_key_path: /data/noise_private.key
prefixes:
  v4: 100.64.0.0/10
  v6: fd7a:115c:a1e0::/48
derp:
  server:
    enabled: true
    region_id: 999
    region_code: lab
    region_name: lab
    stun_listen_addr: 0.0.0.0:3478
    private_key_path: /data/derp_server_private.key
    automatically_add_embedded_derp_region: true
  urls: []
  auto_update_enabled: false
database:
  type: sqlite
  sqlite:
    path: /data/db.sqlite
dns:
  magic_dns: false
  override_local_dns: false
  nameservers:
    global: []
policy:
  mode: file
  path: /etc/headscale/policy.json
unix_socket: /data/headscale.sock
log:
  level: info
`, 0o644)

	must(t, "network", "create", network)
	must(t, "run", "-d", "--name", l.hs, "--network", network, "--network-alias", l.central,
		"-v", dir+":/etc/headscale:ro", "ghcr.io/juanfont/headscale:"+hsv, "serve", "-c", hsConfig)
	if !waitFor(40*time.Second, func() bool {
		_, err := run("exec", l.hs, "headscale", "-c", hsConfig, "users", "list")
		return err == nil
	}) {
		out, _ := run("logs", l.hs)
		t.Fatalf("headscale did not start:\n%s", out)
	}
	must(t, "run", "-d", "--name", l.files, "--network", "container:"+l.hs, "--cap-add", "NET_ADMIN",
		"-v", dir+":/lab:ro", img, "python3", "/lab/files.py", "8443")
	must(t, "run", "-d", "--name", l.ref, "--network", network, "--network-alias", l.refName,
		"--cap-add", "NET_ADMIN", "-v", dir+":/lab:ro", img, "python3", "/lab/files.py", "443")
	ip := func(c string) string {
		return must(t, "inspect", "-f", `{{(index .NetworkSettings.Networks "`+network+`").IPAddress}}`, c)
	}
	l.hsIP, l.refIP = ip(l.hs), ip(l.ref)
	write(t, filepath.Join(dir, "central-ip"), l.hsIP, 0o644)
	l.shape(l.ref, baseRate)

	// The bridge: its own resolver, and a chain LAB for the iptables fault.
	must(t, "run", "-d", "--name", l.edge, "--network", network, "--cap-add", "NET_ADMIN", "-v", dir+":/lab:ro",
		img, "sleep", "infinity")
	must(t, "exec", l.edge, "sh", "-c", "iptables -N LAB && iptables -I OUTPUT -j LAB && "+
		"echo 'nameserver 127.0.0.1' > /etc/resolv.conf")
	must(t, "exec", l.edge, "sh", "/lab/dns.sh")
	for _, u := range []string{"https://" + l.central + "/health", "https://" + l.central + ":8443/probe.bin",
		"https://" + l.refName + "/probe.bin"} {
		if !waitFor(30*time.Second, func() bool {
			_, err := run("exec", l.edge, "curl", "-sf", "-o", "/dev/null", "--cacert", "/lab/tls.crt", u)
			return err == nil
		}) {
			t.Fatalf("the bridge cannot get %s", u)
		}
	}

	for _, f := range faults {
		t.Run(f.class, func(t *testing.T) {
			l.t = t
			// Each fault starts with no history, so its runs are 1 and 2 of a streak.
			must(t, "exec", l.edge, "rm", "-f", "/var/lib/agent/pathcheck.json")
			for n := 1; n <= 2; n++ {
				l.apply(f)
				v, raw := l.once(n)
				t.Logf("%s, run %d: class %s, streak %d, last %s", f.name, n, v.Class, v.Streak, v.Last)
				if v.Class != f.class || v.Streak != n {
					t.Fatalf("%s, run %d: class %q streak %d, want %q streak %d", f.name, n, v.Class, v.Streak,
						f.class, n)
				}
				l.save(f.class, n, raw)
			}
		})
	}
	l.t = t
	l.apply(fault{})

	// node-control reads the recorded answers through its agent client and builds the overview from them.
	cmd := exec.Command("go", "test", "./internal/enroll", "-run", "^TestPathcheckLab$", "-count=1", "-v")
	cmd.Dir = filepath.Join(repoRoot(), "apps", "node-control")
	cmd.Env = append(os.Environ(), "PATHCHECK_LAB_DIR="+l.out)
	out, err := cmd.CombinedOutput()
	t.Logf("node-control:\n%s", out)
	if err != nil {
		t.Fatalf("node-control: %v", err)
	}
}
