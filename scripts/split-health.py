#!/usr/bin/env python3
"""Verify the configured numeric route from the desktop, without local DNS.

Port 443 defaults to verified TLS; other ports remain TCP-only unless a
certificate name is explicitly configured. CONNECT's 200 is not HTTPS proof.
"""
import ipaddress
import re
import subprocess
import sys
from pathlib import Path


def tls_name(target, explicit=""):
    ip, port = target.rsplit(":", 1)
    ip = str(ipaddress.IPv4Address(ip))
    if explicit:
        if len(explicit) > 253 or not all(
            re.fullmatch(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?", label)
            for label in explicit.split(".")
        ):
            raise ValueError("Invalid split TLS certificate name")
        return explicit
    if int(port) != 443:
        return ""
    return {"8.8.8.8": "dns.google", "8.8.4.4": "dns.google",
            "1.1.1.1": "cloudflare-dns.com", "1.0.0.1": "cloudflare-dns.com"}.get(ip, ip)


# Executed inside the desktop. Numeric CONNECT pins the route independent of
# DNS; the certificate name is only used for TLS verification and HTTP Host.
CODE = r"""
import http.client
import socket
import ssl
import sys

def probe(proxy, target, hostname, context=None, port=3128):
    with socket.create_connection((proxy, port), timeout=30) as conn:
        conn.settimeout(30)
        conn.sendall(("CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n").encode("ascii"))
        # Consume all CONNECT headers before wrapping the same socket.
        # No TLS bytes can arrive before the ClientHello.
        with conn.makefile("rb") as stream:
            status = stream.readline(4096).split()
            if len(status) < 2 or not status[0].startswith(b"HTTP/") or status[1] != b"200":
                raise RuntimeError("proxy CONNECT failed")
            total = 0
            while True:
                line = stream.readline(4096)
                total += len(line)
                if line == b"\r\n":
                    break
                if not line.endswith(b"\r\n") or total > 32768:
                    raise RuntimeError("invalid CONNECT response headers")
        if context is None:
            context = ssl.create_default_context()
        with context.wrap_socket(conn, server_hostname=hostname) as tls:
            authority = hostname
            target_port = target.rsplit(":", 1)[1]
            if target_port != "443":
                authority += ":" + target_port
            tls.sendall(("GET / HTTP/1.1\r\nHost: " + authority + "\r\nConnection: close\r\nAccept: */*\r\n\r\n").encode("ascii"))
            with http.client.HTTPResponse(tls) as response:
                response.begin()
                if not 200 <= response.status < 400:
                    raise RuntimeError("unexpected HTTPS response status")
                # Read application data, but do not follow redirects or
                # download an unbounded body. Validate small fixed bodies.
                if response.length is not None and response.length <= 65536:
                    body = response.read()
                else:
                    body = response.read(65536)
                return response.status, len(body)

if __name__ == "__main__":
    try:
        status, size = probe(*sys.argv[1:])
    except (OSError, RuntimeError, http.client.HTTPException) as exc:
        # Do not log request/response data or secrets.
        sys.exit("HTTPS probe failed: " + type(exc).__name__)
    print("PASS: verified TLS, HTTP status %d, response bytes %d" % (status, size))
"""


def main():
    proxy, target, explicit = sys.argv[1:]
    ipaddress.IPv4Address(proxy)
    host, port = target.rsplit(":", 1)
    ipaddress.IPv4Address(host)
    if not port.isascii() or not port.isdecimal() or not 1 <= int(port) <= 65535:
        raise ValueError("Invalid probe port")
    name = tls_name(target, explicit)
    if not name:
        subprocess.run([sys.executable, str(Path(__file__).with_name("connect-probe.py")),
                        proxy, target, "200"], check=True, timeout=80)
        print(f"TCP-only probe {target}; HTTPS not configured")
        return
    print(f"HTTPS probe {target} (certificate: {name})", flush=True)
    subprocess.run(["podman", "--remote=false", "exec", "--user", "dev",
                    "safe-space-rdp-desktop", "python3", "-c", CODE, proxy, target, name],
                   check=True, timeout=75)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, subprocess.SubprocessError) as exc:
        sys.exit(f"Split health check failed: {type(exc).__name__}")
