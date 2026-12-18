"""Static validation of the package manifests used by the desktop build."""
import unittest

from package_manifest import check_packages, requested_packages


class TestPackageManifests(unittest.TestCase):
    def test_valid_and_unique_debian_package_names(self):
        self.assertTrue(requested_packages())

    def test_installed_virtual_and_missing_packages(self):
        rows = [
            "installed\tbind9-dnsutils\tdnsutils (= 1.0), other-dnsutils\n",
            "installed\tgit\t\n",
            "config-files\tobsolete\told-virtual\n",
            "unpacked\tunfinished\tunfinished-virtual\n",
        ]
        missing, virtual = check_packages({"dnsutils", "git", "missing", "old-virtual", "unfinished-virtual"}, rows)
        self.assertEqual(virtual, {"dnsutils": ["bind9-dnsutils"]})
        self.assertEqual(missing, ["missing", "old-virtual", "unfinished-virtual"])

    def test_prefer_real_installed_package(self):
        missing, virtual = check_packages({"foo"}, [
            "installed\tfoo\t\n",
            "installed\tbar\tfoo\n",
        ])
        self.assertEqual(missing, [])
        self.assertEqual(virtual, {})


if __name__ == "__main__":
    unittest.main()
