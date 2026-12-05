import importlib.util
import pathlib
import unittest

ROOT = pathlib.Path(__file__).parents[1]
def load(name):
    spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / (name + ".py"))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod

class TestConfig(unittest.TestCase):
    def test_lists_and_probes(self):
        mod = load("split-config")
        mod.validate("8.8.8.8/32", "", "8.8.8.8:443", "1.1.1.1:443")
        mod.validate("", "1.1.1.1/32", "8.8.8.8:443", "1.1.1.1:443")
        mod.validate("", "1.1.1.1/32", "", "")
        for args in [("8.8.8.8/24", "", "", ""), ("8.8.8.8", "", "", ""), ("8.8.8.8/255.255.255.255", "", "", ""), ("", "0.0.0.0/0", "", ""), ("", "1.1.1.1/32", "1.1.1.1:443", "8.8.8.8:443"), ("", "1.1.1.1/32", "", "1.1.1.1:443")]:
            with self.assertRaises(ValueError):
                mod.validate(*args)

    def test_peer_aliases(self):
        mod = load("peer-hosts")
        self.assertEqual(mod.validate("10.253.87.0/24", ["redis=10.253.87.20"]), "10.253.87.20 redis")
        for value in ["redis=192.168.88.1", "redis=10.253.87.10", "localhost=10.253.87.20", "a b=10.253.87.20"]:
            with self.assertRaises(ValueError):
                mod.validate("10.253.87.0/24", [value])
