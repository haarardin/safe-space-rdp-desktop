"""Check both resolver config and the internal bridge DNS service (UDP and TCP)."""
import json
import subprocess
import sys

CODE = r"""
import socket, struct, sys
gateway = sys.argv[1]
# A local stub is intentional; the desktop must not inherit host DNS.
with open('/etc/resolv.conf') as f:
    servers = [line.split()[1] for line in f if line.split()[:1] == ['nameserver']]
if servers != ['127.0.0.1']:
    raise SystemExit('Unexpected desktop nameservers: ' + repr(servers))
# Probe the bridge directly, not just the system resolver.
query = bytes.fromhex('aabb01000001000000000000') + b'\x07example\x03com\x00\x00\x01\x00\x01'
for kind in (socket.SOCK_DGRAM, socket.SOCK_STREAM):
    with socket.socket(socket.AF_INET, kind) as s:
        s.settimeout(2)
        try:
            s.connect((gateway, 53))
            if kind == socket.SOCK_STREAM:
                # Any accessible TCP DNS listener is unexpected.
                raise SystemExit('Bridge TCP DNS listener reachable')
            s.send(query)
            data = s.recv(4096)
        except (OSError, TimeoutError):
            continue
        if data:
            raise SystemExit('Bridge UDP DNS service responded')
print('PASS: internal DNS forwarding service unavailable')
"""


def main():
    name, network = sys.argv[1:]
    raw = subprocess.check_output(["podman", "--remote=false", "network", "inspect", network], text=True)
    info = json.loads(raw)[0]
    if info.get("dns_enabled") is not False:
        sys.exit("Internal bridge DNS must be disabled")
    gateway = info["subnets"][0]["gateway"]
    subprocess.run(["podman", "--remote=false", "exec", "--user", "dev", name,
                    "python3", "-c", CODE, gateway], check=True, timeout=15)

if __name__ == "__main__":
    main()
