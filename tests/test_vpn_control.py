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
quiesce_remove() { echo "remove $1"; }
network() { echo network; }
egress offline
""")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.splitlines()[:2], ["remove proxy", "remove vpn"])
        self.assertNotIn("network", r.stdout)

    def test_vpn_probe_rejects_direct_mode(self):
        r = self.shell("""
NAME=desktop PROXY=proxy VPN=vpn NETWORK=internal TRANSIT=transit UPLINK=uplink
running() { return 0; }
validate_attachment() { return 0; }
no_default() { return 0; }
vpn_generation() { echo generation; }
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
exists() { return 1; }
vpn_status
""")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("VPN offline", r.stdout)

    def test_shutdown_attempts_both_even_on_cleanup_error(self):
        r = self.shell("""
PROXY=proxy VPN=vpn
quiesce_remove() { echo "remove $1"; [[ $1 != proxy ]]; }
egress_shutdown
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout.splitlines(), ["remove proxy", "remove vpn"])

    def test_failed_network_setup_rolls_back(self):
        r = self.shell("""
PROXY=proxy VPN=vpn
validate_mode() { return 0; }
quiesce_remove() { echo "remove $1"; }
network() { return 42; }
egress vpn
""")
        self.assertEqual(r.returncode, 42, r.stderr)
        self.assertEqual(r.stdout.splitlines(), ["remove proxy", "remove vpn"] * 2)

    def test_status_distinguishes_stopped_containers(self):
        r = self.shell("""
PROXY=proxy VPN=vpn
running() { return 1; }
exists() { return 0; }
vpn_status
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("stopped containers remain", r.stderr)

    def test_probe_rejects_replaced_generation(self):
        r = self.shell("""
NAME=desktop PROXY=proxy VPN=vpn NETWORK=internal TRANSIT=transit UPLINK=uplink
PROXY_IP=10.253.87.10
generation=old
vpn_generation() { echo "$generation"; }
running() { return 0; }
validate_attachment() { return 0; }
no_default() { return 0; }
podman() {
    if [[ $1 == inspect ]]; then echo MODE=vpn; else generation=new; fi
}
die() { echo "$*" >&2; exit 1; }
vpn_probe
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("VPN changed during probe", r.stderr)
