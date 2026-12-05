import importlib.util
import pathlib
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "dns_isolation", pathlib.Path(__file__).parents[1] / "scripts/dns-isolation.py")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class TestDNSIsolation(unittest.TestCase):
    def network(self, **entry):
        return {"driver": "bridge", "internal": True, "dns_enabled": False,
                "ipv6_enabled": False,
                "subnets": [{"subnet": "10.253.87.0/24", **entry}]}

    def test_gatewayless_podman_54(self):
        self.assertEqual(module.probe_targets(self.network()),
                         ["10.253.87.1", "127.0.0.1", "1.1.1.1"])

    def test_explicit_gateway(self):
        self.assertEqual(module.probe_targets(self.network(gateway="10.253.87.254")),
                         ["10.253.87.1", "10.253.87.254", "127.0.0.1", "1.1.1.1"])
        self.assertEqual(module.probe_targets(self.network(gateway="10.253.87.1")),
                         module.probe_targets(self.network()))
        self.assertEqual(module.probe_targets(self.network(gateway=None)),
                         module.probe_targets(self.network()))

    def test_unsafe_metadata_rejected(self):
        for key, value in [("dns_enabled", True), ("internal", False),
                           ("ipv6_enabled", True), ("driver", "macvlan"),
                           ("subnets", [])]:
            with self.subTest(key=key):
                with self.assertRaises(ValueError):
                    module.probe_targets(dict(self.network(), **{key: value}))
        for gateway in ("192.168.88.1", "10.253.87.0", "10.253.87.255", ""):
            with self.subTest(gateway=gateway):
                with self.assertRaises(ValueError):
                    module.probe_targets(self.network(gateway=gateway))

    def test_gatewayless_still_executes_live_probes(self):
        import json
        with patch.object(module.sys, "argv", ["dns-isolation.py", "desktop", "internal"]), \
             patch.object(module.subprocess, "check_output",
                          return_value=json.dumps([self.network()])), \
             patch.object(module.subprocess, "run") as run:
            module.main()
            args = run.call_args.args[0]
            self.assertEqual(args[-3:], ["10.253.87.1", "127.0.0.1", "1.1.1.1"])
            self.assertTrue(run.call_args.kwargs["check"])
            self.assertIn("socket.getaddrinfo", module.CODE)
