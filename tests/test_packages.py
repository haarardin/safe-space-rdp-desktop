"""Static validation of the package manifests used by the desktop build."""
import pathlib
import re
import unittest

ROOT = pathlib.Path(__file__).parents[1]
PACKAGE_NAME = re.compile(r"[a-z0-9][a-z0-9+.-]*")


class TestPackageManifests(unittest.TestCase):
    def test_valid_and_unique_debian_package_names(self):
        seen = {}
        for filename in ("base.txt", "extra.txt"):
            path = ROOT / "packages" / filename
            for line_number, line in enumerate(path.read_text().splitlines(), 1):
                package = line.split("#", 1)[0].strip()
                if not package:
                    continue
                location = f"{filename}:{line_number}"
                self.assertIsNotNone(PACKAGE_NAME.fullmatch(package), location)
                self.assertNotIn(package, seen, f"{package} duplicated: {seen.get(package)}, {location}")
                seen[package] = location
        self.assertTrue(seen, "empty package manifests")


if __name__ == "__main__":
    unittest.main()
