"""Verify DNS isolation, including gateway-less Netavark internal bridges."""
import ipaddress
import json
import subprocess
import sys

CODE = r"""
import errno, socket, sys
# A local stub is intentional; the desktop must not inherit host DNS.
with open('/etc/resolv.conf') as f:
    servers = [line.split()[1] for line in f if line.split()[:1] == ['nameserver']]
if servers != ['127.0.0.1']:
    raise SystemExit('Unexpected desktop nameservers: ' + repr(servers))
# Check both DNS transports at the declared bridge gateway (if present),
# the conventional first usable bridge address, and a public resolver.
query = bytes.fromhex('aabb01000001000000000000') + b'\x07example\x03com\x00\x00\x01\x00\x01'
blocked_errors = {errno.ECONNREFUSED, errno.EHOSTUNREACH, errno.ENETUNREACH,
                  errno.EACCES, errno.EPERM, errno.ETIMEDOUT}
for target in sys.argv[1:]:
    for kind in (socket.SOCK_DGRAM, socket.SOCK_STREAM):
        with socket.socket(socket.AF_INET, kind) as s:
            s.settimeout(2)
            try:
                s.connect((target, 53))
                if kind == socket.SOCK_STREAM:
                    raise SystemExit('TCP DNS listener reachable at ' + target)
                s.send(query)
                s.recv(4096)
            except TimeoutError:
                continue
            except OSError as exc:
                if exc.errno not in blocked_errors:
                    raise
                continue
            raise SystemExit('UDP DNS service responded at ' + target)
# The system resolver itself must also fail; a missing gateway alone is
# not evidence of isolation.
try:
    socket.getaddrinfo('example.com.', 443, socket.AF_INET)
except socket.gaierror:
    pass
else:
    raise SystemExit('External DNS resolved on internal network')
print('PASS: internal DNS forwarding service unavailable')
"""


def probe_targets(info):
    if (info.get("driver") != "bridge" or info.get("internal") is not True
            or info.get("dns_enabled") is not False
            or info.get("ipv6_enabled") is not False):
        raise ValueError("Expected an IPv4 internal bridge with DNS disabled")
    subnets = info.get("subnets")
    if not isinstance(subnets, list) or len(subnets) != 1:
        raise ValueError("Expected exactly one internal IPv4 subnet")
    entry = subnets[0]
    subnet = ipaddress.IPv4Network(entry["subnet"], strict=True)
    if subnet.prefixlen != 24:
        raise ValueError("Expected internal /24 subnet")
    targets = [str(subnet.network_address + 1)]
    gateway = entry.get("gateway")
    if gateway is not None:
        address = ipaddress.IPv4Address(gateway)
        if address not in subnet or address in (subnet.network_address, subnet.broadcast_address):
            raise ValueError("Invalid internal bridge gateway")
        if str(address) not in targets:
            targets.append(str(address))
    # Even on a gateway-less bridge, probe direct public DNS; do not skip
    # DNS checks or synthesize a gateway in the network configuration.
    targets.extend(["127.0.0.1", "1.1.1.1"])
    return targets


def main():
    name, network = sys.argv[1:]
    raw = subprocess.check_output(
        ["podman", "--remote=false", "network", "inspect", network],
        text=True, timeout=15)
    targets = probe_targets(json.loads(raw)[0])
    subprocess.run(
        ["podman", "--remote=false", "exec", "--user", "dev", name,
         "python3", "-c", CODE, *targets], check=True, timeout=35)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, IndexError, TypeError, OSError, subprocess.SubprocessError) as exc:
        sys.exit(f"DNS isolation check failed: {exc}")
