#!/usr/bin/env bash
# Explicit destructive VPN interruption test; restarts the same adapter afterward.
set -euo pipefail
proxy="http://$1:3128"
network=$2 transit=$3
name=safe-space-rdp-desktop
vpn=safe-space-vpn
uplink=${4:?uplink network required}
vpn_uplink=${5:?VPN uplink network required}
podman inspect -f '{{json .NetworkSettings.Networks}}' "$vpn" | python3 -c 'import json,sys; assert set(json.load(sys.stdin))==set(sys.argv[1:])' "$transit" "$vpn_uplink"
actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' safe-space-egress)
if grep -Fxq 'MODE=split' <<<"$actual"; then
    podman inspect -f '{{json .NetworkSettings.Networks}}' safe-space-egress | python3 -c 'import json,sys; assert set(json.load(sys.stdin))==set(sys.argv[1:])' "$network" "$transit" "$uplink"
    protected=$(sed -n 's/^VPN_SPLIT_PROBE=//p' <<<"$actual")
    direct=$(sed -n 's/^DIRECT_SPLIT_PROBE=//p' <<<"$actual")
    [[ -n "$protected" && -n "$direct" ]] || { echo "Configure both split probes before check-vpn" >&2; exit 1; }
    python3 scripts/split-topology.py safe-space-egress "$uplink" "$direct"
    probe(){ python3 scripts/connect-probe.py "$1" "$2" "$3"; }
    protected_tls=$(sed -n 's/^VPN_SPLIT_TLS_NAME=//p' <<<"$actual")
    direct_tls=$(sed -n 's/^DIRECT_SPLIT_TLS_NAME=//p' <<<"$actual")
    healthy(){ python3 scripts/split-health.py "$1" "$2" "$3"; }
    healthy "$1" "$protected" "$protected_tls"
    healthy "$1" "$direct" "$direct_tls"
    trap 'podman start "$vpn" >/dev/null' EXIT
    podman stop "$vpn" >/dev/null
    python3 scripts/split-topology.py safe-space-egress "$uplink" "$direct"
    probe "$1" "$protected" 502
    healthy "$1" "$direct" "$direct_tls"
    podman start "$vpn" >/dev/null
    trap - EXIT
    for ((i=0;i<6;i++)); do
        if healthy "$1" "$protected" "$protected_tls" && healthy "$1" "$direct" "$direct_tls"; then
            echo "PASS: split VPN interruption and recovery; direct route remained available"
            exit 0
        fi
        sleep 2
    done
    echo "FAIL: split VPN did not recover" >&2
    exit 1
fi
grep -Fxq 'MODE=vpn' <<<"$actual" || { echo "Expected vpn or split mode" >&2; exit 1; }
podman inspect -f '{{json .NetworkSettings.Networks}}' safe-space-egress | python3 -c 'import json,sys; assert set(json.load(sys.stdin))==set(sys.argv[1:])' "$network" "$transit"
v4=$(podman exec safe-space-egress ip -4 route show default)
v6=$(podman exec safe-space-egress ip -6 route show default)
[[ -z "$v4" && -z "$v6" ]]
request(){ podman exec --user dev "$name" curl -q --noproxy '' -x "$proxy" -fsS --max-time 35 https://example.com/ -o /dev/null; }
request
restore(){ podman start "$vpn" >/dev/null; }
trap restore EXIT
podman stop "$vpn" >/dev/null
# The proxy must remain reachable and explicitly reject both CONNECTs as unavailable,
# rather than treating a crashed proxy, curl, or podman exec as success.
for url in https://example.com/ https://1.1.1.1/; do
    code=$(podman exec --user dev "$name" curl -q --noproxy '' -x "$proxy" -ksS --max-time 35 -o /dev/null -w '%{http_connect}' "$url" 2>/dev/null || true)
    [[ "$code" == 502 ]] || { echo "FAIL: expected proxy 502 for $url, got $code" >&2; exit 1; }
done
restore
trap - EXIT
for ((i=0;i<6;i++)); do
    if request; then echo "PASS: VPN interruption and recovery"; exit 0; fi
    sleep 2
done
echo "FAIL: VPN did not recover" >&2
exit 1
