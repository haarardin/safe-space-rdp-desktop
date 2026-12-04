#!/usr/bin/env python3
"""Check an HTTP CONNECT response from inside the isolated desktop, without TLS/application data."""
import ipaddress
import subprocess
import sys

CODE = r"""
import socket, sys
proxy, target = sys.argv[1:]
with socket.create_connection((proxy, 3128), timeout=35) as conn:
    conn.settimeout(35)
    conn.sendall(("CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n").encode("ascii"))
    with conn.makefile("rb") as stream:
        status = stream.readline(4096).split()
    if len(status) < 2 or not status[0].startswith(b"HTTP/"):
        raise RuntimeError("invalid proxy response")
    print(status[1].decode("ascii"))
"""

def main():
    proxy, target, expected = sys.argv[1:]
    ipaddress.IPv4Address(proxy)
    addr, port = target.rsplit(":", 1)
    ipaddress.IPv4Address(addr)
    if not 1 <= int(port) <= 65535 or not port.isdecimal():
        raise ValueError("invalid probe port")
    if expected not in ("200", "502"):
        raise ValueError("invalid expected status")
    result = subprocess.check_output(
        ["podman", "--remote=false", "exec", "--user", "dev", "safe-space-rdp-desktop",
         "python3", "-c", CODE, proxy, target], text=True, timeout=75
    ).strip()
    if result != expected:
        raise RuntimeError(f"CONNECT {target}: expected {expected}, got {result}")
    print(f"PASS: CONNECT {target} -> {result}")

if __name__ == "__main__":
    main()
