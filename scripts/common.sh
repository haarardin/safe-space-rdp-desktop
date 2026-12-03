#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$(realpath "${BASH_SOURCE[0]}")")/.."
[[ $EUID != 0 ]] || { echo "Run as your regular user (rootless Podman)." >&2; exit 1; }
RDP_PORT=3389 CPUS=6 MEMORY=8g SHM_SIZE=2g DATA_DIR=./data
INTERNAL_SUBNET=10.253.87.0/24 TRANSIT_SUBNET=10.253.88.0/24 UPLINK_SUBNET=10.253.89.0/24
EGRESS_MODE=direct DNS_IP=1.1.1.1 VPN_PROVIDER=amnezia VPN_CONFIG=./vpn.conf
VPN_IMAGE=localhost/safe-space-amnezia:local
MOUNTS=() EXTRA_BLOCK_CIDRS=() VPN_ARGS=()
[[ ! -f config.sh ]] || source config.sh
DATA_DIR=$(realpath -m -- "$DATA_DIR")
NAME=safe-space-rdp-desktop
IMAGE=localhost/safe-space-rdp-desktop:local
PROXY_IMAGE=localhost/safe-space-egress:local
PROXY=safe-space-egress
VPN=safe-space-vpn
NETWORK=safe-space-rdp-internal
TRANSIT=safe-space-rdp-transit
UPLINK=safe-space-rdp-uplink
SECRET=safe-space-rdp-password
VPN_SECRET=safe-space-vpn-config
RELAY=safe-space-rdp-relay.service
die() { echo "$*" >&2; exit 1; }
[[ "$DATA_DIR" != *:* ]] || die "DATA_DIR cannot contain a colon"
[[ $RDP_PORT =~ ^[0-9]+$ ]] && (( 10#$RDP_PORT >= 1024 && 10#$RDP_PORT <= 65535 )) || die "Invalid RDP_PORT"
proxy_addresses=$(python3 - "$INTERNAL_SUBNET" "$TRANSIT_SUBNET" <<'PY'
import ipaddress,sys
a,b=(ipaddress.IPv4Network(s) for s in sys.argv[1:])
assert a.prefixlen==b.prefixlen==24 and not a.overlaps(b)
print(a[10],b[10])
PY
)
read -r PROXY_IP VPN_IP <<<"$proxy_addresses"
unset proxy_addresses
exists() { podman container exists "$1"; }
running() { [[ $(podman inspect -f '{{.State.Running}}' "$1" 2>/dev/null) == true ]]; }
remove() { if exists "$1"; then podman rm -f "$1" >/dev/null; fi; }
network() {
    [[ $(podman info --format '{{.Host.NetworkBackend}}') == netavark ]] || die "Netavark required"
    [[ $(podman info --format '{{.Host.Security.Rootless}}') == true ]] || die "Rootless Podman required"
    python3 scripts/networks.py ensure "$NETWORK" "$INTERNAL_SUBNET" internal
}
validate_attachment() {
    local name=$1; shift
    podman inspect -f '{{json .NetworkSettings.Networks}}' "$name" | python3 -c '
import sys,json
actual=set(json.load(sys.stdin))
if actual!=set(sys.argv[1:]): sys.exit("Unexpected network attachments: "+str(actual))
' "$@"
}
no_default() {
    local v4 v6
    v4=$(podman exec "$1" ip -4 route show default) || return 1
    v6=$(podman exec "$1" ip -6 route show default) || return 1
    [[ -z "$v4" && -z "$v6" ]] || { echo "$1 has a default route" >&2; return 1; }
}
