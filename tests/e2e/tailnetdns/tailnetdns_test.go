// Package tailnetdns tests the tailnet DNS module of node-control (#286, #285) against a real headscale. It is the Go
// port of the former shell harness scripts/test/tailnet-dns/e2e-docker.sh (ADR 0004, #382).
//
// On one docker network: headscale with dns.extra_records_path in a directory it shares with node-control,
// node-control with the tailnet DNS module and TAILNET_DNS_EXTRA_RECORDS_FILE, two nodes with tag:llm-proxy, and a
// tailscale client. An admin adds records through the API. The test checks that node-control writes them to the file,
// that headscale sends them to the client in the netmap (the client resolves the name itself), that node-control
// answers all addresses of a name (the bridge path), that the file follows a node that goes offline, and that a
// delete removes the name from the client.
//
// #285: two more clients join with tag:dev-a and tag:dev-b. The test adds a zone, a record with rules per tag, and
// CNAME, TXT and SRV records. It checks that each client gets the answer of its own rule from node-control (WhoIs on
// the query source), that a record with rules stays out of the file, and that an unknown name in the zone is
// NXDOMAIN.
//
// It needs Docker; without it the test is skipped. It builds the node-control image from this tree. Run:
// cd tests/e2e && go test ./tailnetdns -v. Environment:
//
//	E2E_HEADSCALE_IMAGE     default ghcr.io/juanfont/headscale:<HEADSCALE_VERSION>
//	E2E_TAILSCALE_IMAGE     default tailscale/tailscale:v<TAILSCALE_VERSION>
//	E2E_NODE_CONTROL_IMAGE  a prebuilt node-control image; default: build one from apps/node-control
//	E2E_KEEP=1              keep the containers on exit, for debugging
package tailnetdns

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	hsConfig = "/etc/headscale/config.yaml"
	base     = "tailnet.e2e.test"
	name     = "proxy.e2e.example"
)

func run(args ...string) (string, error) {
	var out, errb bytes.Buffer
	cmd := exec.Command("docker", args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		return strings.TrimSpace(out.String() + errb.String()), fmt.Errorf("docker %s: %w", args[0], err)
	}
	return strings.TrimSpace(out.String()), nil
}

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func pin(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(), file))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func waitFor(d time.Duration, f func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second) {
		if f() {
			return true
		}
	}
	return f()
}

type env struct {
	t   *testing.T
	hs  string
	cl  string
	nc  string // node-control's tailnet address
	dns string // the shared directory
}

// must runs docker and stops the test on failure, with the logs of the main containers.
func (e *env) must(args ...string) string {
	e.t.Helper()
	out, err := run(args...)
	if err != nil {
		e.t.Fatalf("%v: %s", err, out)
	}
	return out
}

func (e *env) hsx(args ...string) string {
	e.t.Helper()
	return e.must(append([]string{"exec", e.hs, "headscale", "-c", hsConfig}, args...)...)
}

// ip4 is the tailnet IPv4 address of a peer, as client c sees it.
func ip4(c, peer string) string {
	out, err := run("exec", c, "tailscale", "ip", "-4", peer)
	if err != nil {
		return ""
	}
	return out
}

var answerRe = regexp.MustCompile(`(?m)^Address:?\s*(\S+)\s*$`)

// lookup runs nslookup in container c against server and returns the answer lines for typ, sorted: addresses for A,
// the text for TXT, the target for SRV and CNAME, or "NXDOMAIN".
func lookup(c, typ, host, server string) []string {
	out, _ := run("exec", c, "nslookup", "-type="+typ, host, server)
	var res []string
	// Only the lines after "Name:" are answers; the first Address line is the server.
	inAnswer := false
	for _, line := range strings.Split(out, "\n") {
		l := strings.TrimSpace(line)
		switch {
		case strings.Contains(l, "NXDOMAIN"):
			res = append(res, "NXDOMAIN")
		case typ == "txt" && strings.Contains(l, "text ="):
			res = append(res, strings.TrimSpace(l[strings.Index(l, "text =")+len("text ="):]))
		case typ == "srv" && strings.Contains(l, "service ="):
			f := strings.Fields(l)
			res = append(res, f[len(f)-1])
		case typ == "cname" && strings.Contains(l, "canonical name ="):
			f := strings.Fields(l)
			res = append(res, f[len(f)-1])
		case strings.HasPrefix(l, "Name:"):
			inAnswer = true
		case inAnswer && strings.HasPrefix(l, "Address"):
			if m := answerRe.FindStringSubmatch(l); m != nil {
				res = append(res, m[1])
			} else if f := strings.Fields(l); len(f) > 0 {
				res = append(res, f[len(f)-1])
			}
		}
	}
	slices.Sort(res)
	return res
}

func joined(v []string) string { return strings.Join(v, " ") }

// own is the answer of the client's own resolver (tailscale answers from the netmap): its addresses only, so a name
// it does not know is "".
func (e *env) own(host string) string {
	res := lookup(e.cl, "a", host, "100.100.100.100")
	return joined(slices.DeleteFunc(res, func(s string) bool { return s == "NXDOMAIN" }))
}

// api calls the node-control admin API from the client (an untagged node of the admin user).
func (e *env) api(method, path, body string) (string, error) {
	args := []string{"exec", e.cl, "curl", "-fsS", "--max-time", "20", "-X", method,
		"-H", "Content-Type: application/json"}
	if body != "" {
		args = append(args, "-d", body)
	}
	return run(append(args, "http://"+e.nc+path)...)
}

type fileRecord struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (e *env) fileRaw() string {
	b, _ := os.ReadFile(filepath.Join(e.dns, "extra-records.json"))
	return string(b)
}

// fileValues is the IPv4 values of n in the extra records file, sorted.
func (e *env) fileValues(n string) string {
	var recs []fileRecord
	_ = json.Unmarshal([]byte(e.fileRaw()), &recs)
	var v []string
	for _, r := range recs {
		if r.Type == "A" && r.Name == n {
			v = append(v, r.Value)
		}
	}
	slices.Sort(v)
	return joined(v)
}

func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	// The containers read these files as another user; the umask of the test must not hide them.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func headscaleConfig(hs string) string {
	return `server_url: http://` + hs + `:8080
listen_addr: 0.0.0.0:8080
metrics_listen_addr: 127.0.0.1:9090
grpc_listen_addr: 127.0.0.1:50443
grpc_allow_insecure: true
noise:
  private_key_path: /data/noise_private.key
prefixes:
  v4: 100.64.0.0/10
  v6: fd7a:115c:a1e0::/48
derp:
  server:
    enabled: true
    region_id: 999
    region_code: e2e
    region_name: e2e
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
  magic_dns: true
  base_domain: ` + base + `
  override_local_dns: false
  nameservers:
    global: []
  extra_records_path: /dns/extra-records.json
policy:
  mode: file
  path: /etc/headscale/acl.json
unix_socket: /data/headscale.sock
log:
  level: info
`
}

const policy = `{
  "tagOwners": {"tag:node-control": ["e2e@"], "tag:llm-proxy": ["e2e@"], "tag:dev-a": ["e2e@"], "tag:dev-b": ["e2e@"]},
  "acls": [{"action": "accept", "src": ["*"], "dst": ["*:*"]}]
}
`

var keyRe = regexp.MustCompile(`"key":\s*"([^"]+)"`)

func TestTailnetDNS(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker is not available")
	}
	hsImage := envOr("E2E_HEADSCALE_IMAGE", "ghcr.io/juanfont/headscale:"+pin(t, "HEADSCALE_VERSION"))
	tsImage := envOr("E2E_TAILSCALE_IMAGE", "tailscale/tailscale:v"+pin(t, "TAILSCALE_VERSION"))
	ncImage := os.Getenv("E2E_NODE_CONTROL_IMAGE")

	id := fmt.Sprintf("tdns-go-%d", time.Now().UnixNano()%1e6)
	net := id + "-net"
	hs, nc, cl := id+"-hs", id+"-nc", id+"-cl"
	t1, t2, ca, cb := id+"-t1", id+"-t2", id+"-ca", id+"-cb"
	// The shared directory must be visible to Docker Desktop, so it is under the test's temp directory.
	dir := t.TempDir()
	e := &env{t: t, hs: hs, cl: cl, dns: filepath.Join(dir, "dns")}
	builtImage := ""
	t.Cleanup(func() {
		if os.Getenv("E2E_KEEP") == "1" {
			t.Logf("kept: network %s, containers %s-*", net, id)
			return
		}
		if t.Failed() {
			for _, c := range []string{hs, nc, cl} {
				out, _ := run("logs", "--tail", "25", c)
				t.Logf("--- logs %s\n%s", c, out)
			}
		}
		_ = exec.Command("docker", "rm", "-f", cl, ca, cb, t1, t2, nc, hs).Run()
		_ = exec.Command("docker", "network", "rm", net).Run()
		if builtImage != "" {
			_ = exec.Command("docker", "image", "rm", "-f", builtImage).Run()
		}
	})

	// images
	if ncImage == "" {
		ncImage = id + "-node-control"
		e.must("build", "-q", "-t", ncImage, filepath.Join(repoRoot(), "apps", "node-control"))
		builtImage = ncImage
	}
	for _, img := range []string{hsImage, tsImage} {
		if _, err := run("image", "inspect", img); err != nil {
			e.must("pull", "-q", img)
		}
	}

	// The shared directory: headscale reads the file, node-control replaces it by rename. headscale does not start
	// while the file is missing, so it starts with an empty list.
	etc := filepath.Join(dir, "etc")
	for _, d := range []string{etc, e.dns} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// node-control writes the file as its own user: the directory must be writable for it.
	if err := os.Chmod(e.dns, 0o777); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.dns, "extra-records.json"), "[]\n", 0o644)
	writeFile(t, filepath.Join(etc, "config.yaml"), headscaleConfig(hs), 0o644)
	writeFile(t, filepath.Join(etc, "acl.json"), policy, 0o644)
	e.must("network", "create", net)

	// headscale
	e.must("run", "-d", "--name", hs, "--network", net, "-v", etc+":/etc/headscale:ro", "-v", e.dns+":/dns:ro",
		hsImage, "serve", "-c", hsConfig)
	if !waitFor(40*time.Second, func() bool {
		_, err := run("exec", hs, "headscale", "-c", hsConfig, "users", "list")
		return err == nil
	}) {
		t.Fatal("headscale not ready")
	}
	e.hsx("users", "create", "e2e", "--email", "e2e@example.test")
	var users []struct {
		ID   any    `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(e.hsx("users", "list", "-o", "json")), &users); err != nil || len(users) == 0 {
		t.Fatalf("users: %v", err)
	}
	uid := fmt.Sprint(users[0].ID)
	key := func(tag string) string {
		t.Helper()
		args := []string{"preauthkeys", "create", "-u", uid, "-e", "1h", "-o", "json"}
		if tag != "" {
			args = append(args, "--tags", tag)
		}
		m := keyRe.FindStringSubmatch(e.hsx(args...))
		if m == nil {
			t.Fatal("no key in the headscale output")
		}
		return m[1]
	}
	kNC, kCl, kT, kT2, kA, kB := key("tag:node-control"), key(""), key("tag:llm-proxy"), key("tag:llm-proxy"),
		key("tag:dev-a"), key("tag:dev-b")
	apiOut := strings.Split(e.hsx("apikeys", "create", "-e", "1h"), "\n")
	apiKey := strings.TrimSpace(apiOut[len(apiOut)-1])
	if apiKey == "" {
		t.Fatal("no API key")
	}

	// node-control (tailnet DNS on; it owns the extra records file)
	e.must("run", "-d", "--name", nc, "--network", net, "-v", e.dns+":/dns",
		"-e", "HEADSCALE_LOGIN_SERVER=http://"+hs+":8080", "-e", "HEADSCALE_API_KEY="+apiKey,
		"-e", "TAILSCALE_AUTH_KEY="+kNC, "-e", "TAILNET_HOSTNAME=node-control",
		"-e", "ADMIN_USERS=e2e@example.test", "-e", "TAILNET_DNS_DB=/tmp/dns.db", "-e", "TAILNET_DNS_REFRESH=2s",
		"-e", "TAILNET_DNS_EXTRA_RECORDS_FILE=/dns/extra-records.json", ncImage)
	if !waitFor(60*time.Second, func() bool {
		out, err := run("exec", hs, "headscale", "-c", hsConfig, "nodes", "list")
		return err == nil && strings.Contains(out, "node-control")
	}) {
		t.Fatal("node-control did not join")
	}

	// two tagged nodes and a client
	target := func(c, k, host string) {
		e.must("run", "-d", "--name", c, "--network", net, "-e", "TS_AUTHKEY="+k,
			"-e", "TS_EXTRA_ARGS=--login-server=http://"+hs+":8080", "-e", "TS_HOSTNAME="+host,
			"-e", "TS_USERSPACE=true", tsImage)
	}
	target(t1, kT, "llm-a")
	target(t2, kT2, "llm-b")
	// A client in kernel mode, so its queries to node-control leave from its own tailnet address.
	tunClient := func(c, k, host, acceptDNS string) {
		e.must("run", "-d", "--name", c, "--network", net, "--cap-add", "NET_ADMIN", "--device", "/dev/net/tun",
			"-e", "TS_AUTHKEY="+k, "-e", "TS_EXTRA_ARGS=--login-server=http://"+hs+":8080 --accept-dns="+acceptDNS,
			"-e", "TS_HOSTNAME="+host, "-e", "TS_USERSPACE=false", tsImage)
	}
	tunClient(cl, kCl, "client", "true")
	if _, err := run("exec", cl, "sh", "-c", "command -v curl"); err != nil {
		e.must("exec", cl, "apk", "add", "--no-cache", "-q", "curl")
	}
	if !waitFor(60*time.Second, func() bool { return ip4(cl, "llm-a") != "" && ip4(cl, "llm-b") != "" }) {
		t.Fatal("targets did not join")
	}
	a1, a2 := ip4(cl, "llm-a"), ip4(cl, "llm-b")
	e.nc = ip4(cl, "node-control")
	if !waitFor(60*time.Second, func() bool { _, err := e.api("GET", "/dns/state", ""); return err == nil }) {
		t.Fatal("admin listener")
	}
	both := []string{a1, a2}
	slices.Sort(both)
	bothS := joined(both)

	t.Run("a record for the tag: node-control writes it, headscale sends it", func(t *testing.T) {
		if _, err := e.api("POST", "/dns/records", `{"name":"`+name+`","tag":"tag:llm-proxy"}`); err != nil {
			t.Fatalf("create record: %v", err)
		}
		if !waitFor(20*time.Second, func() bool { return e.fileValues(name) == bothS }) {
			t.Errorf("file values %q, want one A record per online node %q", e.fileValues(name), bothS)
		}
		if raw := e.fileRaw(); !strings.Contains(raw, `"AAAA"`) {
			t.Error("no AAAA records in the file")
		} else if !strings.Contains(raw, `"type": "A"`) {
			t.Errorf("file format (name, type, value): %s", raw)
		}
		if !waitFor(30*time.Second, func() bool {
			out, _ := run("exec", cl, "tailscale", "debug", "netmap")
			return strings.Count(out, `"Value": "100.`) == 2
		}) {
			t.Error("headscale does not send both records in the netmap")
		}
		// One address: tailscale answers the first.
		if got := e.own(name); !slices.Contains(both, got) {
			t.Errorf("the client resolves %s to %q, want one of %q", name, got, bothS)
		}
		if got := joined(lookup(cl, "a", name, e.nc)); got != bothS {
			t.Errorf("node-control answers %q for %s, want all addresses %q (the bridge path)", got, name, bothS)
		}
	})

	t.Run("a node goes offline: the file follows", func(t *testing.T) {
		_, _ = run("rm", "-f", t2)
		if !waitFor(90*time.Second, func() bool { return e.fileValues(name) == a1 }) {
			t.Errorf("after llm-b went offline the file has %q, want %q", e.fileValues(name), a1)
		}
		if !waitFor(30*time.Second, func() bool { return e.own(name) == a1 }) {
			t.Errorf("the client resolves %s to %q after failover, want %q", name, e.own(name), a1)
		}
	})

	t.Run("fixed addresses and the state", func(t *testing.T) {
		if _, err := e.api("POST", "/dns/records", `{"name":"fixed.e2e.example","addresses":["100.64.0.99"]}`); err != nil {
			t.Errorf("create fixed: %v", err)
		}
		if !waitFor(30*time.Second, func() bool { return e.own("fixed.e2e.example") == "100.64.0.99" }) {
			t.Errorf("fixed record: the client resolves %q", e.own("fixed.e2e.example"))
		}
		state, _ := e.api("GET", "/dns/state", "")
		if !strings.Contains(state, `"extra_records_file":"/dns/extra-records.json"`) {
			t.Errorf("/dns/state does not name the file: %s", state)
		}
		if !strings.Contains(state, `"split":{}`) {
			t.Errorf("/dns/state gives split lines while the file is on: %s", state)
		}
	})

	t.Run("delete", func(t *testing.T) {
		if _, err := e.api("DELETE", "/dns/records/"+name, ""); err != nil {
			t.Errorf("delete: %v", err)
		}
		if !waitFor(30*time.Second, func() bool { return !strings.Contains(e.fileRaw(), name) }) {
			t.Errorf("%s is still in the file: %s", name, e.fileRaw())
		}
		if !waitFor(30*time.Second, func() bool { return e.own(name) == "" }) {
			t.Errorf("the client still resolves %s (%q)", name, e.own(name))
		}
	})

	t.Run("#285: two clients with different tags get different answers", func(t *testing.T) {
		tunClient(ca, kA, "dev-a", "false")
		tunClient(cb, kB, "dev-b", "false")
		if !waitFor(60*time.Second, func() bool {
			_, ea := run("exec", ca, "tailscale", "ip", "-4")
			_, eb := run("exec", cb, "tailscale", "ip", "-4")
			return ea == nil && eb == nil
		}) {
			t.Fatal("tagged clients did not join")
		}
		if !waitFor(60*time.Second, func() bool {
			_, ea := run("exec", ca, "tailscale", "ping", "-c", "1", e.nc)
			_, eb := run("exec", cb, "tailscale", "ping", "-c", "1", e.nc)
			return ea == nil && eb == nil
		}) {
			t.Error("the tagged clients do not reach node-control")
		}
		q := func(c, typ, host string) string { return joined(lookup(c, typ, host, e.nc)) }
		if _, err := e.api("POST", "/dns/zones", `{"name":"corp.e2e.example"}`); err != nil {
			t.Errorf("create zone: %v", err)
		}
		rec := `{"name":"svc.corp.e2e.example","addresses":["100.64.0.99"],"rules":[` +
			`{"tags":["tag:dev-a"],"addresses":["100.64.0.11"]},{"tags":["tag:dev-b"],"node":"llm-a"}]}`
		if _, err := e.api("POST", "/dns/records", rec); err != nil {
			t.Errorf("create record with rules: %v", err)
		}
		// The first path to node-control can take a moment.
		waitFor(30*time.Second, func() bool { return q(ca, "a", "svc.corp.e2e.example") == "100.64.0.11" })
		waitFor(30*time.Second, func() bool { return q(cb, "a", "svc.corp.e2e.example") == a1 })
		gotA, gotB := q(ca, "a", "svc.corp.e2e.example"), q(cb, "a", "svc.corp.e2e.example")
		gotC := q(cl, "a", "svc.corp.e2e.example")
		if gotA != "100.64.0.11" {
			t.Errorf("the tag:dev-a client gets %q, want its rule 100.64.0.11", gotA)
		}
		if gotB != a1 {
			t.Errorf("the tag:dev-b client gets %q, want the node of its rule %q", gotB, a1)
		}
		if gotC != "100.64.0.99" {
			t.Errorf("a client that no rule matches gets %q, want the default 100.64.0.99", gotC)
		}
		if gotA == gotB {
			t.Error("the two tagged clients get the same answer")
		}
		if got := q(ca, "a", "nothing.corp.e2e.example"); got != "NXDOMAIN" {
			t.Errorf("an unknown name in the zone answers %q, want NXDOMAIN", got)
		}
		if strings.Contains(e.fileRaw(), "svc.corp.e2e.example") {
			t.Error("a record with rules is in the extra records file")
		}
		for _, r := range []string{
			`{"name":"alias.corp.e2e.example","type":"CNAME","target":"svc.corp.e2e.example"}`,
			`{"name":"info.corp.e2e.example","type":"TXT","text":["v=e2e"]}`,
			`{"name":"_http._tcp.corp.e2e.example","type":"SRV","target":"svc.corp.e2e.example","port":8080}`,
		} {
			if _, err := e.api("POST", "/dns/records", r); err != nil {
				t.Errorf("create %s: %v", r, err)
			}
		}
		if got := q(cb, "a", "alias.corp.e2e.example"); !strings.Contains(got, a1) {
			t.Errorf("the CNAME answers %q, want the rule of the client (%s)", got, a1)
		}
		if got := q(ca, "txt", "info.corp.e2e.example"); !strings.Contains(got, "v=e2e") {
			t.Errorf("TXT answers %q", got)
		}
		if got := q(ca, "srv", "_http._tcp.corp.e2e.example"); !strings.Contains(got, "svc.corp.e2e.example") {
			t.Errorf("SRV answers %q", got)
		}
		state, _ := e.api("GET", "/dns/state", "")
		if !strings.Contains(state, `"corp.e2e.example":["`) {
			t.Errorf("/dns/state has no split line for the zone: %s", state)
		}
		page, _ := run("exec", cl, "curl", "-fsS", "--max-time", "10", "http://"+e.nc+"/dns")
		if !strings.Contains(page, "<title>DNS</title>") {
			t.Error("the console does not serve the DNS page")
		}
	})
}
