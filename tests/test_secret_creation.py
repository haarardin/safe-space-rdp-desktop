import pathlib
import subprocess
import unittest

ROOT = pathlib.Path(__file__).parents[1]


class TestSecretCreation(unittest.TestCase):
    def run_helper(self, names, fail=False):
        # Load the real function without sourcing host-specific initialization.
        common = (ROOT / "scripts/common.sh").read_text()
        start = common.index("create_secret() {")
        end = common.index("\n}", start) + 2
        script = common[start:end] + """
podman() {
    if [[ $1 == secret && $2 == ls ]]; then
        if [[ $FAIL == yes ]]; then return 125; fi
        printf '%s\\n' "$NAMES"
    else
        printf '%s\\n' "$*"
    fi
}
create_secret safe-space-test -
"""
        return subprocess.run(["bash", "-eu", "-c", script],
                              env={"NAMES": names, "FAIL": "yes" if fail else "no"},
                              capture_output=True, text=True, cwd=ROOT)

    def test_new_secret_omits_replace(self):
        r = self.run_helper("safe-space-test-other")
        self.assertEqual(r.returncode, 0)
        self.assertEqual(r.stdout.strip(), "secret create safe-space-test -")

    def test_existing_secret_uses_replace(self):
        r = self.run_helper("safe-space-test")
        self.assertEqual(r.returncode, 0)
        self.assertEqual(r.stdout.strip(), "secret create --replace safe-space-test -")

    def test_listing_error_stops_creation(self):
        r = self.run_helper("", fail=True)
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(r.stdout, "")
