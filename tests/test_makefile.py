import pathlib
import subprocess
import unittest

ROOT = pathlib.Path(__file__).parents[1]


class TestMakeRecipes(unittest.TestCase):
    def dry_run(self, target):
        return subprocess.check_output(["make", "-n", target], cwd=ROOT, text=True)

    def test_check_expands_shell_variables_not_make_variables(self):
        output = self.dry_run("check")
        self.assertIn('bash tests/smoke.sh "$RDP_PORT" "$NETWORK" "$PROXY_IP" "${CHECK_MODE:-$EGRESS_MODE}" "$TRANSIT" "$UPLINK" "$RDP_BIND_ADDRESS" "${RDP_ALLOWED_CIDRS[@]}"', output)

    def test_relay_failure_cleanup(self):
        output = self.dry_run("up")
        self.assertIn('(remove "$NAME") || true; egress_shutdown || echo', output)
        self.assertIn('trap - EXIT INT TERM', output)
        self.assertIn('$RDP_BIND_ADDRESS:$RDP_PORT', output)

    def test_rdp_restart_shell_variable(self):
        self.assertIn('running "$NAME"', self.dry_run("rdp-restart"))

    def test_vpn_controls(self):
        on = self.dry_run("vpn-on")
        off = self.dry_run("vpn-off")
        self.assertIn('running "$NAME"', on)
        self.assertIn("egress vpn", on)
        self.assertIn("vpn_probe", on)
        self.assertLess(on.index("unlock_lifecycle"), on.index("vpn_probe"))
        self.assertNotIn("lock_lifecycle", self.dry_run("vpn-status"))
        self.assertIn("egress offline", off)
        for recipe in (on, off):
            self.assertIn("lock_lifecycle", recipe)
            self.assertNotIn("egress direct", recipe)
            self.assertNotIn("desktop_start", recipe)
            self.assertNotIn("desktop_prepare", recipe)
        self.assertIn("vpn_status", self.dry_run("vpn-status"))

    def test_split_controls(self):
        on = self.dry_run("vpn-on")
        self.assertIn('if [[ "$EGRESS_MODE" == split ]]; then egress split; else egress vpn; fi', on)
        split = self.dry_run("egress-split")
        self.assertIn('egress "split"', split)
        self.assertIn("vpn_probe", split)
        self.assertNotIn("desktop_start", split)
