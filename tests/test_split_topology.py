import importlib.util
import pathlib
import unittest

spec = importlib.util.spec_from_file_location("split_topology", pathlib.Path(__file__).parents[1] / "scripts/split-topology.py")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class TestSplitTopology(unittest.TestCase):
    def test_uplink_source(self):
        networks = {"uplink": {"IPAddress": "10.253.89.11"}}
        module.validate(networks, [{"prefsrc": "10.253.89.11"}], [], "uplink")
        with self.assertRaises(ValueError):
            module.validate(networks, [{"prefsrc": "10.253.88.11"}], [], "uplink")
        with self.assertRaises(ValueError):
            module.validate(networks, [{"prefsrc": "10.253.89.11"}], [{"dst": "default"}], "uplink")
