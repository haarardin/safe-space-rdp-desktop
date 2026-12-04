import importlib.util
import ipaddress
import pathlib
import unittest
spec=importlib.util.spec_from_file_location("networks",pathlib.Path(__file__).parents[1]/"scripts/networks.py")
n=importlib.util.module_from_spec(spec);spec.loader.exec_module(n)
class TestNetwork(unittest.TestCase):
    def test_validate(self):
        subnet=ipaddress.IPv4Network("10.253.87.0/24")
        valid={"driver":"bridge","internal":True,"ipv6_enabled":False,"labels":{n.LABEL:"test"},"options":{"isolate":"true"},"subnets":[{"subnet":str(subnet)}],"dns_enabled":True}
        n.validate(valid,"test",subnet,True)
        for k,v in [("internal",False),("ipv6_enabled",True),("labels",{}),("options",{}),("dns_enabled",False),("routes",[{"destination":"0.0.0.0/0"}]),("options",{"isolate":"true","mode":"unmanaged"})]:
            with self.assertRaises(ValueError):
                n.validate(dict(valid,**{k:v}),"test",subnet,True)
