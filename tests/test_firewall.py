import importlib.util
import ipaddress
import pathlib
import unittest

spec = importlib.util.spec_from_file_location("firewall", pathlib.Path(__file__).parents[1] / "scripts/firewall.py")
fw = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fw)


class FirewallTests(unittest.TestCase):
    def test_blocked_ranges(self):
        routes = [{"dst": "default", "gateway": "8.8.4.4"},
                  {"dst": "11.22.33.0/24", "dev": "eth0"}]
        nets = fw.blocked_networks(routes, ["9.9.9.9/32"])
        def blocked(ip):
            return any(ipaddress.ip_address(ip) in net for net in nets)
        for ip in ["10.1.2.3", "172.20.1.2", "192.168.88.1", "127.0.0.1",
                   "100.64.0.2", "169.254.169.254", "11.22.33.44", "8.8.4.4", "9.9.9.9"]:
            self.assertTrue(blocked(ip), ip)
        self.assertFalse(blocked("1.1.1.1"))

    def test_ipv6_and_peer_order(self):
        rules = fw.render([], [])
        self.assertIn('iifname "ssrdp0" meta nfproto ipv6 counter drop', rules)
        self.assertLess(rules.index('iifname "ssrdp0" oifname "ssrdp0" accept'),
                        rules.index('iifname "ssrdp0" ip daddr @blocked4 counter drop'))
        self.assertIn('ct direction reply ct state established,related accept', rules)

    def test_invalid_extra_rejected(self):
        with self.assertRaises(ValueError):
            fw.render([], ["bad"])


if __name__ == "__main__":
    unittest.main()
