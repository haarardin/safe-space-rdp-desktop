"""Validate package names and the installed dpkg manifest (including virtual Provides)."""
import pathlib
import re
import sys
from collections import defaultdict

ROOT = pathlib.Path(__file__).parents[1]
PACKAGE_NAME = re.compile(r"[a-z0-9][a-z0-9+.-]*")


def requested_packages(root=ROOT):
    seen = {}
    for filename in ("base.txt", "extra.txt"):
        for line_number, line in enumerate((root / "packages" / filename).read_text().splitlines(), 1):
            package = line.split("#", 1)[0].strip()
            if not package:
                continue
            location = f"{filename}:{line_number}"
            if not PACKAGE_NAME.fullmatch(package):
                raise ValueError(f"Invalid package name at {location}: {package}")
            if package in seen:
                raise ValueError(f"{package} duplicated: {seen[package]}, {location}")
            seen[package] = location
    if not seen:
        raise ValueError("Empty package manifests")
    return set(seen)


def installed_packages(lines):
    actual = set()
    providers = defaultdict(set)
    for line in lines:
        status, name, provides = line.rstrip("\n").split("\t", 2)
        if status != "installed":
            continue
        actual.add(name)
        for entry in provides.split(","):
            # Provides may be versioned, e.g. "dnsutils (= 1.0)".
            tokens = entry.split()
            if tokens:
                virtual = tokens[0].split(":", 1)[0]
                if PACKAGE_NAME.fullmatch(virtual):
                    providers[virtual].add(name)
    return actual, providers


def check_packages(required, lines):
    actual, providers = installed_packages(lines)
    virtual = {name: sorted(providers[name]) for name in sorted(required - actual) if name in providers}
    missing = sorted(required - actual - virtual.keys())
    return missing, virtual


if __name__ == "__main__":
    try:
        required = requested_packages()
        missing, virtual = check_packages(required, sys.stdin)
    except ValueError as exc:
        sys.exit(f"Invalid package manifest: {exc}")
    for name, provided_by in virtual.items():
        print(f"Virtual package {name} provided by {', '.join(provided_by)}")
    if missing:
        sys.exit("Packages missing or not installed: " + ", ".join(missing))
    print(f"PASS: {len(required)} package requirements satisfied")
