#!/usr/bin/env python3
"""Rootless internal bridges; never reuse an unrestricted or foreign network."""
import ipaddress
import json
import subprocess
import sys

LABEL = "io.safe-space-rdp.network"

def run(*args):
    return subprocess.check_output(args, text=True)

def inspect(name):
    return json.loads(run("podman","--remote=false", "network", "inspect", name))[0]

def validate(n, name, subnet, internal):
    if (n.get("driver") != "bridge" or n.get("internal") is not internal
            or n.get("ipv6_enabled") is not False
            or n.get("labels", {}).get(LABEL) != name
            or n.get("options", {}).get("isolate") != "true"
            or n.get("options", {}).get("mode", "managed") != "managed"
            or n.get("routes")
            or [s["subnet"] for s in n.get("subnets", [])] != [str(subnet)]):
        raise ValueError(f"Unsafe existing network {name}; do not reuse it")
    if internal and n.get("dns_enabled") is not False:
        raise ValueError(f"Unsafe DNS-enabled internal network {name}; see DNS migration in docs/setup.md")

def routes():
    return json.loads(run("ip", "-j", "-4", "route", "show", "table", "all"))

def ensure(name, cidr, internal):
    subnet = ipaddress.IPv4Network(cidr)
    if subnet.prefixlen != 24 or not any(subnet.subnet_of(ipaddress.IPv4Network(s))
            for s in ("10.0.0.0/8","172.16.0.0/12","192.168.0.0/16")):
        raise ValueError("Use a private IPv4 /24")
    names = run("podman","--remote=false","network","ls","--format","{{.Name}}").splitlines()
    for other in names:
        n = inspect(other)
        if other == name:
            validate(n,name,subnet,internal)
        else:
            for s in n.get("subnets", []):
                net = ipaddress.ip_network(s["subnet"])
                if net.version == 4 and net.overlaps(subnet):
                    raise ValueError(f"{name} overlaps Podman network {other}: {net}")
    for r in routes():
        dst = r.get("dst","default")
        if dst not in ("default","0.0.0.0/0") and subnet.overlaps(ipaddress.IPv4Network(dst,strict=False)):
            raise ValueError(f"{name} overlaps host route {dst}")
    if name not in names:
        cmd = ["podman","--remote=false","network","create","--driver","bridge","--opt","isolate=true",
               "--label",f"{LABEL}={name}","--subnet",str(subnet)]
        if internal:
            cmd.extend(["--internal", "--disable-dns"])
        subprocess.run(cmd+[name],check=True)
    validate(inspect(name),name,subnet,internal)

def blocks(extra):
    nets = [ipaddress.IPv4Network(x,strict=False) for x in extra]
    for r in routes():
        dst = r.get("dst","default")
        if dst not in ("default","0.0.0.0/0"):
            nets.append(ipaddress.IPv4Network(dst,strict=False))
        for hop in [r]+r.get("nexthops",[]):
            if hop.get("gateway"):
                nets.append(ipaddress.IPv4Network(hop["gateway"]))
    return " ".join(map(str,ipaddress.collapse_addresses(nets)))

if __name__ == "__main__":
    try:
        if sys.argv[1] == "blocks":
            print(blocks(sys.argv[2:]))
        elif sys.argv[1] == "ensure" and len(sys.argv)==5 and sys.argv[4] in ("internal","outbound"):
            ensure(sys.argv[2],sys.argv[3],sys.argv[4]=="internal")
        else:
            raise ValueError("invalid invocation")
    except (ValueError, KeyError, OSError, subprocess.CalledProcessError) as e:
        sys.exit(f"Network preflight failed: {e}")
