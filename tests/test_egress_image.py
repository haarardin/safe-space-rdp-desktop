import pathlib
import tempfile
import shutil
import subprocess
import unittest

ROOT = pathlib.Path(__file__).parents[1] / "egress"


class TestEgressImage(unittest.TestCase):
    def test_build_context_contains_all_package_sources(self):
        # Build precisely the sources selected by the Containerfile COPY line.
        lines = (ROOT / "Containerfile").read_text().splitlines()
        copy = next(line for line in lines if line.startswith("COPY go.mod "))
        self.assertEqual(copy.split()[-1], "./")
        with tempfile.TemporaryDirectory() as tmp:
            for pattern in copy.split()[1:-1]:
                matches = list(ROOT.glob(pattern))
                self.assertTrue(matches, pattern)
                for path in matches:
                    shutil.copy(path, tmp)
            subprocess.run(["go", "build", "-o", "egress", "."], cwd=tmp, check=True)
