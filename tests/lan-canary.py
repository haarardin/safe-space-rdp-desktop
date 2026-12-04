#!/usr/bin/env python3
"""Prove a real host-local listening service is not reachable by the desktop."""
import http.server
import socket
import subprocess
import sys
import threading

NAME = "safe-space-rdp-desktop"


def podman(*args):
    return subprocess.check_output(["podman", "--remote=false", *args], text=True, timeout=20)


def main():
    mode, proxy = sys.argv[1:]
    # A UDP connect selects the host's source IP without sending a packet.
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as route:
        route.connect(("1.1.1.1", 53))
        address = route.getsockname()[0]
    if address.startswith("127.") or address == "0.0.0.0":
        raise RuntimeError("Cannot identify a non-loopback host address")

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"safe-space-host-canary")
        def log_message(self, *_):
            pass

    with http.server.HTTPServer((address, 0), Handler) as server:
        port = server.server_port
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            # Positive control: this exact host address and port is listening.
            with socket.create_connection((address, port), timeout=3) as client:
                client.sendall(b"GET / HTTP/1.0\r\n\r\n")
                assert b"200" in client.recv(256)
            # Check TCP rather than HTTP success: a protocol error is not isolation.
            podman("exec", "--user", "dev", NAME, "python3", "-c",
                   "import socket,sys; s=socket.socket(); s.settimeout(3); "
                   "rc=s.connect_ex((sys.argv[1],int(sys.argv[2]))); "
                   "s.close(); assert rc!=0, 'Host listener reachable directly'",
                   address, str(port))
            if mode != "offline":
                code = podman("exec", "--user", "dev", NAME, "curl",
                              "--noproxy", "", "-x", proxy, "-sS", "-o", "/dev/null",
                              "-w", "%{http_code}", "--max-time", "8",
                              f"http://{address}:{port}/")
                if code != "403":
                    raise RuntimeError(f"Expected proxy denial of host listener, got {code}")
            print(f"PASS: live host listener at {address}:{port} blocked")
        finally:
            server.shutdown()
            worker.join()


if __name__ == "__main__":
    main()
