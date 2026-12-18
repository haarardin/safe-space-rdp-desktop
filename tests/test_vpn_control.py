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
NAME=desktop PROXY=proxy VPN=vpn NETWORK=internal TRANSIT=transit UPLINK=uplink VPN_UPLINK=vpn-uplink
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

    def test_invalid_mtu_rejected_before_removing_live_routes(self):
        for value in ("575", "9001", "invalid", "01000"):
            with self.subTest(value=value):
                r = self.shell(f"""
PROXY=proxy VPN=vpn VPN_PROVIDER=amnezia VPN_MTU_OVERRIDE={value}
validate_mode() {{ return 0; }}
quiesce_remove() {{ echo "remove $1"; }}
die() {{ echo "$*" >&2; exit 1; }}
egress vpn
""")
                self.assertNotEqual(r.returncode, 0)
                self.assertIn("Invalid VPN_MTU_OVERRIDE", r.stderr)
                self.assertNotIn("remove", r.stdout)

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
NAME=desktop PROXY=proxy VPN=vpn NETWORK=internal TRANSIT=transit UPLINK=uplink VPN_UPLINK=vpn-uplink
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

    def test_secret_mount_path_matches_image_and_custom_token(self):
        script = (ROOT / "scripts/egress.sh").read_text()
        image = (ROOT / "vpn/amnezia/Containerfile").read_text()
        fixture = (ROOT / "tests/fixtures/reject-socks/Containerfile").read_text()
        self.assertIn("target=/etc/safe-space/vpn-config,uid=65532,gid=65532,mode=0400", script)
        self.assertIn("-config /etc/safe-space/vpn-config", script)
        self.assertIn("install -o 65532 -g 65532 -m 0400 /dev/null /etc/safe-space/vpn-config", image)
        self.assertIn("install -o 65532 -g 65532 -m 0400 /dev/null /etc/safe-space/vpn-config", fixture)
        self.assertNotIn("/run/secrets/vpn-config", script)
        r = self.shell(r"""
arg=@CONFIG@
args+=("${arg//@CONFIG@/\/etc\/safe-space\/vpn-config}")
printf '%s\n' "${args[0]}"
""")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.strip(), "/etc/safe-space/vpn-config")

    def test_probe_rejects_wrong_mode_before_network_probe(self):
        r = self.shell("""
NAME=desktop PROXY=proxy VPN=vpn NETWORK=internal TRANSIT=transit UPLINK=uplink VPN_UPLINK=vpn-uplink
vpn_generation() { echo generation; }
running() { return 0; }
validate_attachment() { return 0; }
no_default() { return 0; }
podman() { echo MODE=vpn; }
die() { echo "$*" >&2; exit 1; }
vpn_probe split generation
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("Requested VPN mode changed", r.stderr)

    def test_probe_rejects_changed_generation_before_probe(self):
        r = self.shell("""
vpn_generation() { echo new; }
die() { echo "$*" >&2; exit 1; }
vpn_probe split old
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("generation changed before probe", r.stderr)

    def test_list_driven_effective_modes(self):
        for requested, vpn, direct, expected in [
            ("vpn", "", "", "vpn"),
            ("split", "", "", "vpn"),
            ("vpn", "8.8.8.8/32", "", "split"),
            ("vpn", "", "1.1.1.1/32", "split"),
            ("split", "", "1.1.1.1/32", "split"),
            ("offline", "8.8.8.8/32", "1.1.1.1/32", "offline"),
            ("direct", "8.8.8.8/32", "1.1.1.1/32", "direct"),
        ]:
            with self.subTest(requested=requested, vpn=vpn, direct=direct):
                r = self.shell(f"""
validate_mode() {{ return 0; }}
VPN_SPLIT_CIDRS=({vpn})
DIRECT_SPLIT_CIDRS=({direct})
effective_egress_mode {requested}
""")
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertEqual(r.stdout.strip(), expected)

    def test_both_lists_rejected(self):
        r = self.shell("""
validate_mode() { return 0; }
die() { echo "$*" >&2; exit 1; }
VPN_SPLIT_CIDRS=(8.8.8.8/32)
DIRECT_SPLIT_CIDRS=(1.1.1.1/32)
effective_egress_mode vpn
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("Fill only one", r.stderr)

    def test_split_runtime_rejects_stale_policy(self):
        r = self.shell("""
PROXY=proxy
VPN_SPLIT_CIDRS=()
DIRECT_SPLIT_CIDRS=(1.1.1.1/32)
VPN_SPLIT_PROBE= DIRECT_SPLIT_PROBE=
podman() { printf '%s\\n' MODE=split VPN_SPLIT_CIDRS=8.8.8.8/32 DIRECT_SPLIT_CIDRS= VPN_SPLIT_PROBE= DIRECT_SPLIT_PROBE=; }
die() { echo "$*" >&2; exit 1; }
validate_split_runtime
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("Runtime split policy differs", r.stderr)

    def test_bundled_vpn_readiness_waits_for_listener(self):
        r = self.shell("""
VPN=vpn PROXY=proxy VPN_IP=10.253.88.10
running() { return 0; }
sleep() { :; }
attempts=0
podman() {
    [[ $1 == exec ]] || return 1
    attempts=$((attempts+1))
    [[ $attempts == 3 ]]
}
wait_bundled_vpn
test "$attempts" = 3
""")
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_bundled_vpn_readiness_reports_logs_if_adapter_exits(self):
        r = self.shell("""
VPN=vpn PROXY=proxy VPN_IP=10.253.88.10
running() { [[ $1 != vpn ]]; }
podman() { echo "$*"; }
wait_bundled_vpn
""")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("logs --tail 50 vpn", r.stderr)

    def test_vpn_build_context_allows_every_go_source(self):
        # The strict allowlist must not accidentally omit new Go sources.
        directory = ROOT / "vpn/amnezia"
        rules = set((directory / ".containerignore").read_text().splitlines())
        self.assertIn("**", rules)
        for source in directory.glob("*.go"):
            self.assertIn("!" + source.name, rules, source.name)

    def test_adapter_and_proxy_use_separate_uplinks(self):
        script = (ROOT / "scripts/egress.sh").read_text()
        self.assertIn('--network "$TRANSIT:ip=$VPN_IP" --network "$VPN_UPLINK"', script)
        self.assertIn('validate_attachment "$VPN" "$TRANSIT" "$VPN_UPLINK"', script)
        self.assertIn('opts+=(--network "$UPLINK")', script)
        self.assertNotIn('validate_attachment "$VPN" "$TRANSIT" "$UPLINK"', script)

