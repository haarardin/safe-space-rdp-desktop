"""Early syntax and probe membership validation before any lifecycle mutation."""
import ipaddress
import re
import sys


def validate(vpn, direct, vpn_probe, direct_probe, vpn_tls="", direct_tls=""):
    if bool(vpn) == bool(direct):
        raise ValueError("Exactly one split CIDR list must be nonempty")
    tokens = (vpn or direct).split()
    if any("/" not in s or not s.rsplit("/", 1)[1].isascii() or not s.rsplit("/", 1)[1].isdecimal() or str(int(s.rsplit("/", 1)[1])) != s.rsplit("/", 1)[1] for s in tokens):
        raise ValueError("Use IPv4/prefix-length CIDR notation")
    prefixes = [ipaddress.IPv4Network(s, strict=True) for s in tokens]
    if not prefixes or any(n.prefixlen == 0 for n in prefixes):
        raise ValueError("Use nonempty canonical IPv4 CIDRs; /0 is not a split rule")
    if bool(vpn_probe) != bool(direct_probe):
        raise ValueError("Configure both split probes or neither")
    for probe, wanted, tls in ((vpn_probe, True, vpn_tls), (direct_probe, False, direct_tls)):
        if tls and (not probe or len(tls) > 253 or not all(
                re.fullmatch(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?", label)
                for label in tls.split("."))):
            raise ValueError("Invalid or unpaired TLS certificate name")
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
