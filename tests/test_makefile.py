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
        self.assertIn('remove "$NAME"; remove "$PROXY"; remove "$VPN"', output)
        self.assertIn('$RDP_BIND_ADDRESS:$RDP_PORT', output)
