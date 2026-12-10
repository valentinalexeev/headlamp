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


@unittest.skipUnless(shutil.which("ansible-playbook"), "ansible-playbook is not installed")
class Guard(unittest.TestCase):
    def test_host_addresses_dropped_after_the_accepts(self):
        text = render_guard({})
        local = text.index("fib daddr type local drop")
        self.assertLess(text.index("tcp dport { 1055, 8443 } accept"), local)
        self.assertLess(text.rindex("dport 53 accept"), local)
        self.assertLess(local, text.index("127.0.0.0/8"))


if __name__ == "__main__":
    unittest.main()
