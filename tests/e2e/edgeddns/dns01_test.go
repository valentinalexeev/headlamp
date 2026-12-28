package edgeddns

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const pebbleImage = "ghcr.io/letsencrypt/pebble:2.7.0"

// dnsPlugins reads the plugins of the caddy-dns image, so that the test runs the versions that ship.
func dnsPlugins(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".github/components.json"))
	if err != nil {
		t.Fatal(err)
	}
	var comps []struct {
		Image string            `json:"image"`
		Args  map[string]string `json:"args"`
	}
	if err := json.Unmarshal(b, &comps); err != nil {
		t.Fatal(err)
	}
	for _, c := range comps {
		if c.Image == "caddy-dns" && c.Args["DNS_PLUGINS"] != "" {
			return c.Args["DNS_PLUGINS"]
		}
	}
	t.Fatal("no caddy-dns image with DNS_PLUGINS in .github/components.json")
	return ""
}

// TestBridgeCertificateDNS01 is the DNS-01 path of the reality-ingress role (#568): the caddy-dns image and the shared
// rfc2136 provider file get a certificate from an ACME test CA (Pebble). The name has no address record, so the CA
// cannot reach the bridge, and the challenge record is a CNAME to a second zone, the only one the key may change.
// The other provider files are validated with the same image; they need a cloud account to run.
func TestBridgeCertificateDNS01(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker is not available")
	}
	root := repoRoot(t)
	dir := t.TempDir()
	id := fmt.Sprintf("dns01-e2e-%d", time.Now().UnixNano()%1e6)
	sub := "10.231.10"
	net := id + "-net"
	const host, challenge = "bridge.site.example", "_acme-challenge.bridge.acme.example"

	docker(t, "build", "-q", "-t", id+"-caddy", "--build-arg", "DNS_PLUGINS="+dnsPlugins(t, root),
		filepath.Join(root, "examples/compose/control/caddy"))
	t.Cleanup(func() { _ = exec.Command("docker", "image", "rm", "-f", id+"-caddy", id+"-bind").Run() })
	buildBind(t, id)
	docker(t, "network", "create", "--subnet", sub+".0/24", net)
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", id+"-dns", id+"-ca", id+"-bridge").Run()
		_ = exec.Command("docker", "network", "rm", net).Run()
	})

	key := make([]byte, 32)
	_, _ = rand.Read(key)
	tsig := base64.StdEncoding.EncodeToString(key)
	dnsDir, caDir, cfgDir := filepath.Join(dir, "dns"), filepath.Join(dir, "ca"), filepath.Join(dir, "cfg")
	for _, d := range []string{dnsDir, caDir, cfgDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Recursion is on, so that a query of the CA follows the CNAME, as a public resolver does.
	write(t, filepath.Join(dnsDir, "named.conf"), fmt.Sprintf(`options { directory "/var/cache/bind"; listen-on { any; }; listen-on-v6 { none; }; recursion yes; allow-recursion { any; }; allow-query { any; }; allow-transfer { none; }; dnssec-validation no; };
key "e2e-key." { algorithm hmac-sha256; secret "%s"; };
zone "site.example" { type primary; file "/var/lib/bind/site.db"; };
zone "acme.example" { type primary; file "/var/lib/bind/acme.db"; update-policy { grant e2e-key. name %s. TXT; }; };
`, tsig, challenge))
	soa := "$TTL 60\n@ IN SOA ns.%[1]s. hostmaster.%[1]s. 1 60 60 600 60\n@ IN NS ns.%[1]s.\nns IN A %[2]s.2\n"
	write(t, filepath.Join(dnsDir, "site.db"),
		fmt.Sprintf(soa, "site.example", sub)+"_acme-challenge.bridge IN CNAME "+challenge+".\n")
	write(t, filepath.Join(dnsDir, "acme.db"), fmt.Sprintf(soa, "acme.example", sub))
	docker(t, "run", "-d", "--name", id+"-dns", "--network", net, "--ip", sub+".2", "-v", dnsDir+":/zone:ro", id+"-bind",
		"sh", "-c", "mkdir -p /var/lib/bind /var/cache/bind && cp /zone/*.db /var/lib/bind/ && "+
			"chown -R named /var/lib/bind /var/cache/bind && exec named -u named -g -c /zone/named.conf")

	ca := id + "-ca"
	if out, err := exec.Command("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
		"-nodes", "-days", "1", "-subj", "/CN="+ca, "-addext", "subjectAltName=DNS:"+ca,
		"-keyout", filepath.Join(caDir, "key.pem"), "-out", filepath.Join(caDir, "cert.pem")).CombinedOutput(); err != nil {
		t.Fatalf("CA server certificate: %v\n%s", err, out)
	}
	if err := os.Chmod(filepath.Join(caDir, "key.pem"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(caDir, "pebble.json"), `{"pebble":{"listenAddress":"0.0.0.0:14000","managementListenAddress":"0.0.0.0:15000",
"certificate":"/ca/cert.pem","privateKey":"/ca/key.pem","httpPort":80,"tlsPort":443,"ocspResponderURL":"","externalAccountBindingRequired":false}}`)
	docker(t, "run", "-d", "--name", ca, "--network", net, "-v", caDir+":/ca:ro", "-e", "PEBBLE_VA_NOSLEEP=1",
		"-e", "PEBBLE_WFE_NONCEREJECT=0", pebbleImage, "-config", "/ca/pebble.json", "-dnsserver", sub+".2:53")

	// The site block has the form that the role renders; "ca" and "ca_root" point it at the test CA.
	providers := filepath.Join(root, "ansible/roles/reality-ingress/files/caddy-dns")
	site := func(provider, opts string) string {
		return "{\n\tadmin off\n\thttp_port 80\n\thttps_port 8443\n\tauto_https disable_redirects\n\tstorage file_system /data\n}\n" +
			":80 {\n\trespond 404\n}\n" + host + ":8443 {\n\tbind 127.0.0.1\n\timport /dns/" + provider + ".caddy {\n" + opts +
			"\t\tdns_challenge_override_domain " + challenge + "\n\t}\n\trespond 404\n}\n"
	}
	env := []string{"-e", "GCP_PROJECT=p", "-e", "CLOUDFLARE_API_TOKEN=" + strings.Repeat("a", 40),
		"-e", "RFC2136_KEY_NAME=e2e-key.", "-e", "RFC2136_KEY_ALG=hmac-sha256", "-e", "RFC2136_KEY=" + tsig,
		"-e", "RFC2136_SERVER=" + sub + ".2:53", "-v", cfgDir + ":/cfg:ro", "-v", providers + ":/dns:ro", "-v", caDir + ":/ca:ro"}
	for _, p := range []string{"googleclouddns", "route53", "cloudflare", "rfc2136"} {
		write(t, filepath.Join(cfgDir, p), site(p, "\t\tresolvers "+sub+".2\n"))
		docker(t, append(append([]string{"run", "--rm"}, env...),
			id+"-caddy", "caddy", "validate", "--adapter", "caddyfile", "--config", "/cfg/"+p)...)
	}

	write(t, filepath.Join(cfgDir, "Caddyfile"),
		site("rfc2136", "\t\tca https://"+ca+":14000/dir\n\t\tca_root /ca/cert.pem\n\t\tresolvers "+sub+".2\n"))
	docker(t, append(append([]string{"run", "-d", "--name", id + "-bridge", "--network", net}, env...),
		id+"-caddy", "caddy", "run", "--adapter", "caddyfile", "--config", "/cfg/Caddyfile")...)

	// hy2-cert-sync of the role looks for <state>/certificates/<issuer>/<host>/<host>.crt and the .key next to it.
	for range 90 {
		out, _ := exec.Command("docker", "exec", id+"-bridge", "sh", "-c",
			"ls /data/certificates/*/"+host+"/"+host+".crt /data/certificates/*/"+host+"/"+host+".key").Output()
		if strings.Count(string(out), host+"/"+host) == 2 {
			return
		}
		time.Sleep(time.Second)
	}
	caddyLog, _ := exec.Command("docker", "logs", id+"-bridge").CombinedOutput()
	dnsLog, _ := exec.Command("docker", "logs", "--tail", "20", id+"-dns").CombinedOutput()
	t.Fatalf("no certificate for %s\ncaddy:\n%s\ndns:\n%s", host, caddyLog, dnsLog)
}
