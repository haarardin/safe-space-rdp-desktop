#!/usr/bin/env python3
"""Test configured host listener using an allowed local source if available."""
import ipaddress
import json
import socket
import subprocess
import sys
import time

bind, port, *cidrs = sys.argv[1:]
networks = [ipaddress.IPv4Network(c) for c in cidrs]
interfaces = json.loads(subprocess.check_output(["ip", "-j", "-4", "addr", "show"], text=True))
local = [a["local"] for iface in interfaces for a in iface.get("addr_info", []) if a.get("family") == "inet"]
allowed = [a for a in local if any(ipaddress.IPv4Address(a) in n for n in networks)]
if bind in allowed:
    source = bind
else:
    source = allowed[0] if allowed else None
target = (source or "127.0.0.1") if bind == "0.0.0.0" else bind


def receive(sock, n):
    b = b""
    while len(b) < n:
        chunk = sock.recv(n - len(b))
        if not chunk:
            raise OSError("unexpected EOF")
        b += chunk
    return b


if source is None:
    # Do not silently allow the host for tests. A remote-only ACL is valid.
    with socket.create_connection((target, int(port)), 3) as sock:
        try:
            sock.sendall(bytes.fromhex("030000130ee000000000000100080003000000"))
            assert sock.recv(4) == b"", "Unallowlisted host received an RDP response"
        except ConnectionResetError:
            pass
    print("PASS: local source rejected; RDP handshake NOT verified (test from an allowed remote client)")
else:
    for i in range(15):
        try:
            with socket.create_connection((target, int(port)), 5, source_address=(source, 0)) as sock:
                sock.sendall(bytes.fromhex("030000130ee000000000000100080003000000"))
                hdr = receive(sock, 4)
                assert hdr[:2] == b"\x03\x00", hdr
                size = int.from_bytes(hdr[2:], "big")
                assert 19 <= size <= 1024, size
                reply = receive(sock, size - 4)
                assert reply[1] == 0xd0 and reply[7] == 2 and int.from_bytes(reply[11:15], "little") == 1, reply
            print(f"PASS: RDP TLS negotiation at {target}:{port} from {source}")
            break
        except (OSError, AssertionError):
            if i == 14:
                raise
            time.sleep(1)
