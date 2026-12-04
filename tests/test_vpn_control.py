import pathlib
import subprocess
import unittest

ROOT = pathlib.Path(__file__).parents[1]


class TestVPNControl(unittest.TestCase):
    def shell(self, body):
        return subprocess.run(["bash", "-eu", "-o", "pipefail", "-c",
                               "source scripts/egress.sh\n" + body],
                              cwd=ROOT, capture_output=True, text=True)

    def test_offline_removes_proxy_before_adapter(self):
        r = self.shell("""
PROXY=proxy VPN=vpn
validate_mode() { [[ $1 == offline ]]; }
remove() { echo "remove $1"; }
network() { echo network; }
egress offline
""")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.splitlines()[:3], ["remove proxy", "remove vpn", "network"])

    def test_vpn_probe_rejects_direct_mode(self):
        r = self.shell("""
NAME=desktop PROXY=proxy VPN=vpn NETWORK=internal TRANSIT=transit UPLINK=uplink
running() { return 0; }
validate_attachment() { return 0; }
no_default() { return 0; }
podman() { echo MODE=direct; }
die() { echo "$*" >&2; exit 1; }
vpn_probe
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("Proxy not in VPN mode", r.stderr)

    def test_status_offline(self):
        r = self.shell("""
PROXY=proxy VPN=vpn
running() { return 1; }
vpn_status
""")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("VPN offline", r.stdout)
