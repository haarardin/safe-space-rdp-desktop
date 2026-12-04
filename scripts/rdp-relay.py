#!/usr/bin/env python3
"""IPv4 RDP ingress only: allowlisted source -> fixed local Podman exec."""
import argparse
import ipaddress
import logging
import os
import signal
import socket
import subprocess
import threading

LOG = logging.getLogger("rdp-relay")


def policy(bind, port, cidrs):
    address = ipaddress.IPv4Address(bind)
    if address.is_multicast or address == ipaddress.IPv4Address("255.255.255.255"):
        raise ValueError("RDP_BIND_ADDRESS must be a local unicast IPv4 address or 0.0.0.0")
    if not 1024 <= port <= 65535:
        raise ValueError("RDP_PORT must be 1024–65535")
    if not cidrs:
        raise ValueError("RDP_ALLOWED_CIDRS must not be empty")
    networks = tuple(ipaddress.IPv4Network(cidr, strict=True) for cidr in cidrs)
    if any(n.prefixlen == 0 for n in networks):
        raise ValueError("RDP_ALLOWED_CIDRS must not contain 0.0.0.0/0")
    return str(address), networks


def permitted(source, networks):
    address = ipaddress.IPv4Address(source)
    return any(address in network for network in networks)


def notify_ready():
    address = os.environ.get("NOTIFY_SOCKET")
    if address:
        if address.startswith("@"):
            address = "\0" + address[1:]
        with socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM) as sock:
            sock.connect(address)
            sock.sendall(b"READY=1")


def serve(listener, networks, command, stop, max_clients=32):
    """Only accepted peers get a subprocess; no shell or user-controlled target."""
    listener.settimeout(0.25)
    children = set()
    try:
        while not stop.is_set():
            children = {p for p in children if p.poll() is None}
            try:
                conn, peer = listener.accept()
            except socket.timeout:
                continue
            with conn:
                if not permitted(peer[0], networks):
                    LOG.info("Denied RDP peer %s", peer[0])
                    continue
                if len(children) >= max_clients:
                    LOG.warning("RDP connection limit reached")
                    continue
                conn.setblocking(True)
                try:
                    # Podman receives the TCP stream as stdin/stdout, without a
                    # PTY. TLS and RDP are end-to-end to the container's XRDP.
                    child = subprocess.Popen(command, stdin=conn, stdout=conn,
                                             close_fds=True)
                except OSError:
                    LOG.exception("Failed to start RDP backend")
                    continue
                children.add(child)
    finally:
        for child in children:
            if child.poll() is None:
                child.terminate()
        for child in children:
            try:
                child.wait(timeout=2)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bind", required=True)
    parser.add_argument("--port", required=True, type=int)
    parser.add_argument("--allow", nargs="+", required=True)
    parser.add_argument("--validate", action="store_true")
    parser.add_argument("--podman", default="/usr/bin/podman")
    args = parser.parse_args()
    try:
        address, networks = policy(args.bind, args.port, args.allow)
    except ValueError as exc:
        parser.error(str(exc))
    if args.validate:
        return
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(message)s")
    stop = threading.Event()
    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, lambda *_: stop.set())
    command = [args.podman, "--remote=false", "exec", "-i", "--user", "dev",
               "safe-space-rdp-desktop", "nc", "-N", "127.0.0.1", "3389"]
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        listener.bind((address, args.port))
        listener.listen(32)
        LOG.info("Listening on %s:%d; allowed: %s", address, args.port,
                 ", ".join(map(str, networks)))
        notify_ready()
        serve(listener, networks, command, stop)


if __name__ == "__main__":
    main()
