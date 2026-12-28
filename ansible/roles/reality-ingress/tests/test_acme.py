"""ACME challenge of the Caddy front (#568): HTTP-01 stays as it was, DNS-01 uses the shared provider files.

Run: python3 -m unittest ansible/roles/reality-ingress/tests/test_acme.py (needs ansible-playbook; skips without
it). group-outbounds.sh runs it for `make test-ansible-roles`.
"""
import json
import os
import shutil
import subprocess
import tempfile
import unittest

from test_group_outbounds import BASE_VARS, ROLE
from test_xhttp import CADDY_VARS, render_caddy

PROVIDERS = {
    "googleclouddns": {"GCP_PROJECT": "p"},
    "route53": {},
    "cloudflare": {"CLOUDFLARE_API_TOKEN": "t" * 40},
    "rfc2136": {"RFC2136_KEY_NAME": "k.", "RFC2136_KEY_ALG": "hmac-sha256", "RFC2136_KEY": "YQ==",
                "RFC2136_SERVER": "192.0.2.53:53"},
}
# The TLS part of the Caddyfile before #568, byte for byte.
HTTP01 = """# Plain HTTP: only the ACME HTTP-01 challenge (answered by Caddy itself
# before these routes). Everything else is a bare 404.
:80 {
	respond 404
}

# Self-steal target of Reality (front.example:443); loopback only.
front.example:8443 {
	bind 127.0.0.1

	# Let's Encrypt via HTTP-01 on public :80 only (8443 is not reachable).
	tls {
		issuer acme {
			disable_tlsalpn_challenge
		}
	}

	# The public enrolment paths"""


def dns01(provider, **extra):
    return {"reality_acme_challenge": "dns-01", "reality_acme_dns_provider": provider,
            "reality_acme_dns_env": PROVIDERS.get(provider, {}), **extra}


def play(tasks, extra):
    """Runs tasks with the role defaults; returns the finished process and the temporary output file's text."""
    with tempfile.TemporaryDirectory() as tmp:
        out = os.path.join(tmp, "out")
        for name, content in (("play.yml", [{"hosts": "localhost", "gather_facts": False, "tasks": tasks}]),
                              ("vars.json", {**BASE_VARS, **CADDY_VARS, "out": out, **extra})):
            with open(os.path.join(tmp, name), "w") as f:
                json.dump(content, f)
        r = subprocess.run(["ansible-playbook", os.path.join(tmp, "play.yml"), "-i", "localhost,", "-c", "local",
                            "-e", "@" + os.path.join(ROLE, "defaults", "main.yml"),
                            "-e", "@" + os.path.join(tmp, "vars.json")],
                           capture_output=True, text=True, timeout=120)
        text = ""
        if os.path.exists(out):
            with open(out) as f:
                text = f.read()
        return r, text


def template(name, extra):
    r, text = play([{"ansible.builtin.template": {"src": os.path.join(ROLE, "templates", name), "dest": "{{ out }}"}}],
                   extra)
    if r.returncode != 0:
        raise AssertionError(r.stdout[-2000:] + r.stderr[-2000:])
    return text


def acme_preflight(extra):
    r, _ = play([{"ansible.builtin.include_tasks": os.path.join(ROLE, "tasks", "preflight-acme.yml")}], extra)
    return r.returncode == 0, r.stdout + r.stderr


@unittest.skipUnless(shutil.which("ansible-playbook"), "ansible-playbook is not installed")
class ACME(unittest.TestCase):
    IMAGE = {"caddy_image": "ghcr.io/example/caddy-dns@sha256:" + "0" * 64}

    def test_default_is_unchanged(self):
        self.assertIn(HTTP01, render_caddy({}))
        unit = template("caddy-ingress.service.j2", {"caddy_state_dir": "/var/lib/c"})
        self.assertNotIn("EnvironmentFile", unit)

    def test_dns01_imports_the_provider_file(self):
        for p in PROVIDERS:
            text = render_caddy(dns01(p))
            self.assertIn(f"\timport /etc/c/dns/{p}.caddy\n", text)
            self.assertNotIn("issuer acme", text)
            self.assertNotIn("HTTP-01", text)
            self.assertTrue(os.path.isfile(os.path.join(ROLE, "files", "caddy-dns", p + ".caddy")))

    def test_dns01_options(self):
        text = render_caddy(dns01("rfc2136", reality_acme_dns_resolvers=["192.0.2.1", "192.0.2.2:5353"],
                                  reality_acme_dns_override_domain="_acme-challenge.b.acme.example"))
        self.assertIn("\timport /etc/c/dns/rfc2136.caddy {\n\t\tresolvers 192.0.2.1 192.0.2.2:5353\n"
                      "\t\tdns_challenge_override_domain _acme-challenge.b.acme.example\n\t}\n", text)

    def test_environment_file(self):
        self.assertIn("EnvironmentFile=/etc/c/acme-dns.env\n", template("caddy-ingress.service.j2", dns01("route53")))
        env = template("acme-dns.env.j2", dns01("cloudflare", reality_acme_dns_env={"CLOUDFLARE_API_TOKEN": 'a"b\\c$d'}))
        self.assertIn('CLOUDFLARE_API_TOKEN="a\\"b\\\\c$d"\n', env)
        self.assertNotIn("GOOGLE_APPLICATION_CREDENTIALS", env)
        env = template("acme-dns.env.j2", dns01("googleclouddns", reality_acme_dns_credentials='{"type": "x"}'))
        self.assertIn('GOOGLE_APPLICATION_CREDENTIALS="/etc/c/acme-dns.json"\n', env)

    def test_preflight_accepts(self):
        for extra in [{}] + [{**dns01(p), **self.IMAGE} for p in PROVIDERS] + [
                {**dns01("cloudflare", reality_acme_dns_env={"CLOUDFLARE_API_TOKEN": "cfut_" + "t" * 60}), **self.IMAGE},
                {**dns01("googleclouddns", reality_acme_dns_credentials='{"type": "x"}'), **self.IMAGE}]:
            ok, log = acme_preflight(extra)
            self.assertTrue(ok, log[-2000:])

    def test_preflight_refuses(self):
        secret = "s3cr3tvalue"
        for want, extra in [
            ("must be http-01", {"reality_acme_challenge": "tls-alpn-01"}),
            ("must be googleclouddns", {**dns01("other"), **self.IMAGE}),
            ("needs a value for: CLOUDFLARE_API_TOKEN",
             {**dns01("cloudflare", reality_acme_dns_env={"CLOUDFLARE_API_TOKEN": ""}), **self.IMAGE}),
            ("format of a Cloudflare API token",
             {**dns01("cloudflare", reality_acme_dns_env={"CLOUDFLARE_API_TOKEN": secret}), **self.IMAGE}),
            ("RFC2136_KEY_NAME", {**dns01("rfc2136", reality_acme_dns_env={"RFC2136_KEY": secret}), **self.IMAGE}),
            ("one-line", {**dns01("route53", reality_acme_dns_env={"A": secret + "\nB=1"}), **self.IMAGE}),
            ("only for googleclouddns", {**dns01("route53", reality_acme_dns_credentials=secret), **self.IMAGE}),
            ("caddy-dns image", dns01("route53")),
        ]:
            ok, log = acme_preflight(extra)
            self.assertFalse(ok, want)
            self.assertIn(want, " ".join(log.split()))
            self.assertNotIn(secret, log)


if __name__ == "__main__":
    unittest.main()
