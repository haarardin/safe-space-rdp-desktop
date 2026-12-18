#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$(realpath "${BASH_SOURCE[0]}")")/.."
[[ $EUID != 0 ]] || { echo "Run as your regular user (rootless Podman)." >&2; exit 1; }
RDP_BIND_ADDRESS=127.0.0.1
RDP_ALLOWED_CIDRS=("127.0.0.1/32")
RDP_PORT=3389 CPUS=6 MEMORY=8g SHM_SIZE=2g DATA_DIR=./data
INTERNAL_SUBNET=10.253.87.0/24 TRANSIT_SUBNET=10.253.88.0/24 UPLINK_SUBNET=10.253.89.0/24 VPN_UPLINK_SUBNET=10.253.90.0/24
EGRESS_MODE=offline DNS_IP=1.1.1.1 VPN_PROVIDER=amnezia VPN_CONFIG=./vpn.conf
VPN_IMAGE=localhost/safe-space-amnezia:local
MOUNTS=() EXTRA_BLOCK_CIDRS=() VPN_ARGS=() VPN_SPLIT_CIDRS=() DIRECT_SPLIT_CIDRS=() PEER_HOSTS=()
VPN_SPLIT_PROBE= DIRECT_SPLIT_PROBE=
VPN_SPLIT_TLS_NAME= DIRECT_SPLIT_TLS_NAME=
VPN_MTU_OVERRIDE=
PROXY_MAX_CONNECTIONS=256 PROXY_CONNECT_TIMEOUT=30s PROXY_IDLE_TIMEOUT=10m PROXY_TUNNEL_MAX_LIFETIME=24h
PROXY_MAX_IDLE_CONNECTIONS=64 PROXY_MAX_IDLE_CONNECTIONS_PER_HOST=8 PROXY_KEEPALIVE_TIMEOUT=60s
VPN_MAX_CONNECTIONS=384 VPN_CONNECT_TIMEOUT=20s
[[ ! -f config.sh ]] || source config.sh
DATA_DIR=$(realpath -m -- "$DATA_DIR")
# Keep lifecycle lock FD out of long-lived container monitor processes.
podman() { command podman --remote=false "$@" 9>&-; }
export -f podman
NAME=safe-space-rdp-desktop
IMAGE=localhost/safe-space-rdp-desktop:local
PROXY_IMAGE=localhost/safe-space-egress:local
PROXY=safe-space-egress
VPN=safe-space-vpn
NETWORK=safe-space-rdp-internal
TRANSIT=safe-space-rdp-transit
UPLINK=safe-space-rdp-uplink
VPN_UPLINK=safe-space-rdp-vpn-uplink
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
# A Podman error (125) is not evidence that a container does not exist.
exists() {
    local rc
    if podman container exists "$1"; then return 0; else rc=$?; fi
    [[ $rc == 1 ]] || die "Cannot determine whether $1 exists (Podman exit $rc)"
    return 1
}
running() {
    if ! exists "$1"; then return 1; fi
    local state
    state=$(podman inspect -f '{{.State.Running}}' "$1") || die "Cannot inspect $1"
    [[ $state == true ]]
}
remove() { if exists "$1"; then podman rm -f "$1" >/dev/null; fi; }
quiesce_remove() {
    local name=$1 failed=0
    if ! exists "$name"; then return 0; fi
    if running "$name"; then
        podman stop --time 3 "$name" >/dev/null || failed=1
    fi
    # Still attempt force removal after stop failure. Do not ignore a Podman error.
    remove "$name" || failed=1
    if exists "$name"; then
        echo "Container remains after removal: $name" >&2
        return 1
    fi
    return "$failed"
}
# Some Podman releases fail with --replace when the secret does not yet exist.
# Only use --replace for an existing exact name; propagate listing errors.
create_secret() {
    local name=$1 source=$2 names
    names=$(podman secret ls --format '{{.Name}}') || return 1
    if grep -Fxq -- "$name" <<<"$names"; then
        podman secret create --replace "$name" "$source"
    else
        podman secret create "$name" "$source"
    fi
}
unlock_lifecycle() { flock -u 9; exec 9>&-; }
lock_lifecycle() {
    # All checkouts use the same fixed container/network identities.
    local dir="/run/user/$(id -u)"
    [[ -d "$dir" && -O "$dir" ]] || die "A host user runtime directory is required"
    exec 9>"$dir/safe-space-rdp.lock"
    flock -n 9 || die "Another Safe Space lifecycle operation is running"
}
validate_mode() {
    [[ "$1" == direct || "$1" == vpn || "$1" == split || "$1" == offline ]] || die "Use direct, vpn, split or offline"
}
wait_tcp() {
    local name=$1 port=$2
    for ((i=0;i<40;i++)); do
        running "$name" || return 1
        if podman exec "$name" nc -z -w 1 127.0.0.1 "$port" >/dev/null 2>&1; then return 0; fi
        sleep .5
    done
    return 1
}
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
