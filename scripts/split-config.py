"""Early syntax and probe membership validation before any lifecycle mutation."""
import ipaddress
import sys


def validate(vpn, direct, vpn_probe, direct_probe):
    if bool(vpn) == bool(direct):
        raise ValueError("Exactly one split CIDR list must be nonempty")
    prefixes = [ipaddress.IPv4Network(s, strict=True) for s in (vpn or direct).split()]
    if not prefixes or any(n.prefixlen == 0 for n in prefixes):
        raise ValueError("Use nonempty canonical IPv4 CIDRs; /0 is not a split rule")
    if bool(vpn_probe) != bool(direct_probe):
        raise ValueError("Configure both split probes or neither")
    for probe, wanted in ((vpn_probe, True), (direct_probe, False)):
        if not probe:
            continue
        host, port = probe.rsplit(":", 1)
        address = ipaddress.IPv4Address(host)
        if not port.isascii() or not port.isdecimal() or not 1 <= int(port) <= 65535:
            raise ValueError("Invalid probe port")
        matched = any(address in n for n in prefixes)
        if (matched if vpn else not matched) != wanted:
            raise ValueError("Split probe does not match expected route")


if __name__ == "__main__":
    try:
        validate(*sys.argv[1:])
    except ValueError as exc:
        sys.exit(f"Invalid split configuration: {exc}")
