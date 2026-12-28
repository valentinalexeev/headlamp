"""Renders ingress-guard.nft.j2 with real ansible and checks the order of the xray_out rules (#532).

Run: python3 -m unittest ansible/roles/reality-ingress/tests/test_guard.py (needs ansible-playbook; skips without
it). group-outbounds.sh runs it for `make test-ansible-roles`.
"""
import json
import os
import shutil
import subprocess
import tempfile
import unittest

from test_acme import play
from test_group_outbounds import BASE_VARS, ROLE


def render_guard(extra):
    """Renders the nftables file through ansible and returns the text."""
    with tempfile.TemporaryDirectory() as tmp:
        out = os.path.join(tmp, "guard.nft")
        play = os.path.join(tmp, "play.yml")
        with open(play, "w") as f:
            json.dump([{"hosts": "localhost", "gather_facts": False, "tasks": [{"ansible.builtin.template": {
                "src": os.path.join(ROLE, "templates", "ingress-guard.nft.j2"), "dest": out}}]}], f)
        varsf = os.path.join(tmp, "vars.json")
        with open(varsf, "w") as f:
            json.dump({**BASE_VARS, "reality_dest": "127.0.0.1:8443", "xray_user": "xray", **extra}, f)
        r = subprocess.run(["ansible-playbook", play, "-i", "localhost,", "-c", "local", "-e",
                            "@" + os.path.join(ROLE, "defaults", "main.yml"), "-e", "@" + varsf],
                           capture_output=True, text=True, timeout=120)
        if r.returncode != 0:
            raise AssertionError(r.stdout[-2000:] + r.stderr[-2000:])
        with open(out) as f:
            return f.read()


def grant_preflight(extra):
    """Runs only the preflight task of the grant group ports; returns whether it passed, and its output."""
    with open(os.path.join(ROLE, "tasks", "preflight.yml")) as f:
        tasks = f.read().split("\n- name: ")
    task = next(t for t in tasks if t.startswith("Check the ports of the tailnet grant groups"))
    with tempfile.TemporaryDirectory() as tmp:
        path = os.path.join(tmp, "task.yml")
        with open(path, "w") as f:
            f.write("- name: " + task)
        r, _ = play([{"ansible.builtin.include_tasks": path}], extra)
    return r.returncode == 0, r.stdout + r.stderr


@unittest.skipUnless(shutil.which("ansible-playbook"), "ansible-playbook is not installed")
class Guard(unittest.TestCase):
    def test_host_addresses_dropped_after_the_accepts(self):
        text = render_guard({})
        local = text.index("fib daddr type local drop")
        self.assertLess(text.index("tcp dport { 1055, 8443 } accept"), local)
        self.assertLess(text.rindex("dport 53 accept"), local)
        self.assertLess(local, text.index("127.0.0.0/8"))

    def test_grant_group_ports_accepted(self):
        groups = [{"id": "g-0a1b2c3d"}, {"id": "g-4e5f6a7b"}]
        text = render_guard({"socks_grant_groups": groups})
        self.assertIn("ip daddr 127.0.0.1 tcp dport { 1055, 1056, 1057, 8443 } accept", text)
        text = render_guard({"socks_grant_groups": groups[:1], "socks_grant_port_base": "2000"})
        self.assertIn("ip daddr 127.0.0.1 tcp dport { 1055, 2000, 8443 } accept", text)

    def test_grant_group_ports_with_ipv6_socks(self):
        text = render_guard({"socks_grant_groups": [{"id": "g-0a1b2c3d"}], "socks_listen": "[::1]:1055"})
        self.assertIn("ip daddr 127.0.0.1 tcp dport { 1056, 8443 } accept", text)
        self.assertIn("ip6 daddr ::1 tcp dport { 1055 } accept", text)

    def test_preflight_of_the_grant_ports(self):
        groups = [{"id": f"g-0000000{i}"} for i in range(9)]
        ok, log = grant_preflight({"socks_grant_groups": groups[:8]})
        self.assertTrue(ok, log[-2000:])
        for extra in [{"socks_grant_groups": groups}, {"socks_grant_groups": groups[:1], "socks_grant_port_base": "x"},
                      {"socks_grant_groups": groups[:1], "socks_grant_port_base": 1055},
                      {"socks_grant_groups": groups[:2], "socks_grant_port_base": 10084},
                      {"socks_grant_groups": groups[:1], "socks_grant_port_base": 18443},
                      {"socks_grant_groups": groups[:1], "socks_grant_port_base": 8443,
                       "reality_dest": "127.0.0.1:8443"},
                      {"socks_grant_groups": groups[:1], "socks_listen": "[::1]:1056"},
                      {"socks_grant_groups": groups[:1], "enroll_upstream": "localhost:1056"}]:
            ok, log = grant_preflight(extra)
            self.assertFalse(ok, extra)
            self.assertIn("socks_grant_groups must have at most 8 entries", " ".join(log.split()))


if __name__ == "__main__":
    unittest.main()
