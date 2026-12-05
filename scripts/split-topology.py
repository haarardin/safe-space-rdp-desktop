#!/usr/bin/env python3
"""Check that the direct probe routes through the declared uplink, never an internal bridge."""
import ipaddress
import json
import subprocess
import sys


def podman(*args):
    return json.loads(subprocess.check_output(
        ["podman", "--remote=false", *args], text=True, timeout=15))


def validate(networks, routes, defaults6, uplink):
    expected = networks[uplink]["IPAddress"]
    if not expected or len(routes) != 1 or routes[0].get("prefsrc") != expected:
        raise ValueError("direct route does not use uplink source IP")
    if defaults6:
        raise ValueError("unexpected IPv6 default route")


def main():
    name, uplink, target = sys.argv[1:]
    address = str(ipaddress.IPv4Address(target.rsplit(":", 1)[0]))
    networks = podman("inspect", "-f", "{{json .NetworkSettings.Networks}}", name)
    routes = podman("exec", name, "ip", "-j", "-4", "route", "get", address)
    defaults6 = podman("exec", name, "ip", "-j", "-6", "route", "show", "default")
    validate(networks, routes, defaults6, uplink)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, subprocess.SubprocessError) as error:
        sys.exit(f"Split topology check failed: {error}")
