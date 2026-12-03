#!/usr/bin/env python3
"""Render host nftables rules for the dedicated rootful bridge (IPv4 only)."""
import argparse
import ipaddress
import json
import subprocess

BRIDGE = "ssrdp0"
SUBNET = ipaddress.IPv4Network("10.253.87.0/24")
GATEWAY = "10.253.87.1"
STATIC = """
0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8
169.254.0.0/16 172.16.0.0/12 192.0.0.0/24 192.0.2.0/24
192.88.99.0/24 192.168.0.0/16 198.18.0.0/15
198.51.100.0/24 203.0.113.0/24 224.0.0.0/3
""".split()


def routes():
    return json.loads(subprocess.check_output(
        ["ip", "-j", "-4", "route", "show", "table", "all"], text=True))


def blocked_networks(route_list, extra):
    result = [ipaddress.IPv4Network(n, strict=False) for n in STATIC + list(extra)]
    for route in route_list:
        dst = route.get("dst", "default")
        if dst not in ("default", "0.0.0.0/0"):
            result.append(ipaddress.IPv4Network(dst, strict=False))
        if route.get("gateway"):
            result.append(ipaddress.IPv4Network(route["gateway"]))
        for hop in route.get("nexthops", []):
            if hop.get("gateway"):
                result.append(ipaddress.IPv4Network(hop["gateway"]))
    return list(ipaddress.collapse_addresses(result))


def render(route_list, extra):
    blocked = ", ".join(map(str, blocked_networks(route_list, extra)))
    # add/delete/recreate only this table in one atomic nft transaction.
    return f"""add table inet safe_space_rdp
delete table inet safe_space_rdp
table inet safe_space_rdp {{
    set blocked4 {{
        type ipv4_addr
        flags interval
        elements = {{ {blocked} }}
    }}
    chain protect_host {{
        type filter hook input priority -10; policy accept;
        iifname != "{BRIDGE}" return
        meta nfproto ipv6 counter drop
        ip saddr != {SUBNET} counter drop
        ct state invalid counter drop
        ct direction reply ct state established,related accept
        ip daddr {GATEWAY} udp dport 53 accept
        ip daddr {GATEWAY} tcp dport 53 accept
        counter drop
    }}
    chain protect_forward {{
        type filter hook forward priority -10; policy accept;
        iifname "{BRIDGE}" meta nfproto ipv6 counter drop
        oifname "{BRIDGE}" meta nfproto ipv6 counter drop
        iifname "{BRIDGE}" ip saddr != {SUBNET} counter drop
        iifname "{BRIDGE}" oifname "{BRIDGE}" accept
        iifname "{BRIDGE}" ip daddr @blocked4 counter drop
        iifname "{BRIDGE}" ct state invalid counter drop
        iifname "{BRIDGE}" accept
        oifname "{BRIDGE}" ct state established,related accept
        oifname "{BRIDGE}" counter drop
    }}
}}
"""


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check-overlap", action="store_true")
    parser.add_argument("extra", nargs="*")
    args = parser.parse_args()
    route_list = routes()
    if args.check_overlap:
        for route in route_list:
            dst = route.get("dst", "default")
            if dst not in ("default", "0.0.0.0/0") and route.get("dev") != BRIDGE:
                if SUBNET.overlaps(ipaddress.IPv4Network(dst, strict=False)):
                    raise SystemExit(f"Safe Space subnet overlaps host route: {route}")
        return
    print(render(route_list, args.extra), end="")


if __name__ == "__main__":
    main()
