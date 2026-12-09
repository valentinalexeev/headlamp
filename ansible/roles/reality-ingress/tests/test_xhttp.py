"""Renders config.base.json.j2 and Caddyfile.j2 with real ansible and checks the XHTTP inbound (#520).

Run: python3 -m unittest ansible/roles/reality-ingress/tests/test_xhttp.py (needs ansible-playbook; skips without
it). group-outbounds.sh runs it for `make test-ansible-roles`.
"""
import json
import os
import shutil
import subprocess
import tempfile
import unittest

from test_group_outbounds import BASE_VARS, ROLE, render

XHTTP = {
    "xhttp_enabled": True, "xhttp_path": "abcdefabcdefabcdef12", "xhttp_edge_secret": "s" * 40,
    "xhttp_decryption": "mlkem768x25519plus.native.600s.SERVERHALF", "xhttp_edge_host": "edge.example.com",
}
CADDY_VARS = {"ingress_host": "front.example", "caddy_state_dir": "/var/lib/c", "caddy_config_dir": "/etc/c",
              "enroll_self_service": False, "enroll_upstream": "127.0.0.1:9", "ansible_managed": "managed"}


def render_caddy(extra):
    """Renders the Caddyfile through ansible and returns the text."""
    with tempfile.TemporaryDirectory() as tmp:
        out = os.path.join(tmp, "Caddyfile")
        play = os.path.join(tmp, "play.yml")
        with open(play, "w") as f:
            json.dump([{"hosts": "localhost", "gather_facts": False, "tasks": [{"ansible.builtin.template": {
                "src": os.path.join(ROLE, "templates", "Caddyfile.j2"), "dest": out}}]}], f)
        varsf = os.path.join(tmp, "vars.json")
        with open(varsf, "w") as f:
            json.dump({**BASE_VARS, **CADDY_VARS, **extra}, f)
        r = subprocess.run(["ansible-playbook", play, "-i", "localhost,", "-c", "local", "-e",
                            "@" + os.path.join(ROLE, "defaults", "main.yml"), "-e", "@" + varsf],
                           capture_output=True, text=True, timeout=120)
        if r.returncode != 0:
            raise AssertionError(r.stdout[-2000:] + r.stderr[-2000:])
        with open(out) as f:
            return f.read()


@unittest.skipUnless(shutil.which("ansible-playbook"), "ansible-playbook is not installed")
class XHTTPInbound(unittest.TestCase):
    def test_off_by_default(self):
        cfg = render({})
        self.assertNotIn("xhttp-in", [i["tag"] for i in cfg["inbounds"]])
        self.assertNotIn("xhttp", render_caddy({}))

    def test_inbound(self):
        cfg = render(XHTTP)
        tags = [i["tag"] for i in cfg["inbounds"]]
        self.assertEqual(tags, ["reality-in", "xhttp-in", "api"])
        xh = cfg["inbounds"][1]
        self.assertEqual((xh["listen"], xh["port"], xh["protocol"]), ("127.0.0.1", 18443, "vless"))
        self.assertEqual(xh["settings"], {"clients": [], "decryption": XHTTP["xhttp_decryption"]})
        self.assertNotIn("security", xh["streamSettings"])
        s = xh["streamSettings"]["xhttpSettings"]
        self.assertEqual(s["path"], "/abcdefabcdefabcdef12")
        self.assertEqual((s["mode"], s["uplinkHTTPMethod"], s["uplinkDataPlacement"], s["uplinkDataKey"]),
                         ("packet-up", "GET", "header", "X-Data"))
        self.assertEqual(s["scMaxEachPostBytes"], 12000)
        self.assertNotIn(XHTTP["xhttp_edge_secret"], json.dumps(cfg))

    def test_with_hy2(self):
        cfg = render({**XHTTP, "hy2_enabled": True, "hy2_obfs_password": "p" * 16})
        self.assertEqual([i["tag"] for i in cfg["inbounds"]], ["reality-in", "hy2-in", "xhttp-in", "api"])

    def test_caddy_route(self):
        text = render_caddy(XHTTP)
        self.assertIn("path /abcdefabcdefabcdef12 /abcdefabcdefabcdef12/*", text)
        self.assertIn("header X-Edge-Key " + XHTTP["xhttp_edge_secret"], text)
        self.assertIn("reverse_proxy http://127.0.0.1:18443", text)
        self.assertIn("header_up -X-Edge-Key", text)
        # the route comes before the catch-all 404
        self.assertLess(text.index("handle @xhttp"), text.rindex("respond 404"))
        if shutil.which("caddy"):
            with tempfile.NamedTemporaryFile("w", suffix=".caddy") as f:
                f.write(text.replace("import /etc/c/enroll-paths.caddy", "@enroll path /x\n\t@self path /y"))
                f.flush()
                r = subprocess.run(["caddy", "adapt", "--config", f.name, "--adapter", "caddyfile"],
                                   capture_output=True, text=True)
                self.assertEqual(r.returncode, 0, r.stderr)


if __name__ == "__main__":
    unittest.main()
