"""Validate trusted static peer aliases; no DNS forwarding or runtime socket."""
import ipaddress
import re
import sys


def validate(subnet, entries):
    network = ipaddress.IPv4Network(subnet)
    names = set()
    output = []
    for entry in entries:
        name, sep, ip = entry.partition("=")
        if not sep or not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9-]{0,62}", name):
            raise ValueError("peer aliases must be single DNS labels: name=IPv4")
        name = name.lower()
        address = ipaddress.IPv4Address(ip)
        if name in names or name in {"localhost", "workstation", "safe-space-rdp-desktop"}:
            raise ValueError("duplicate or reserved peer name")
        if address not in network or int(address) - int(network.network_address) in (0, 1, 10, network.num_addresses - 1):
            raise ValueError("peer must use an internal non-reserved address")
        names.add(name)
        output.append(f"{address} {name}")
    return "\n".join(output)


if __name__ == "__main__":
    try:
        print(validate(sys.argv[1], sys.argv[2:]))
    except ValueError as exc:
        sys.exit(f"Invalid PEER_HOSTS: {exc}")
