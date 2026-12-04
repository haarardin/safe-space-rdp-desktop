#!/usr/bin/env bash
# Explicit destructive VPN interruption test; restarts the same adapter afterward.
set -euo pipefail
proxy="http://$1:3128"
network=$2 transit=$3
name=safe-space-rdp-desktop
vpn=safe-space-vpn
podman inspect -f '{{json .NetworkSettings.Networks}}' safe-space-egress | python3 -c 'import json,sys; assert set(json.load(sys.stdin))==set(sys.argv[1:])' "$network" "$transit"
v4=$(podman exec safe-space-egress ip -4 route show default)
v6=$(podman exec safe-space-egress ip -6 route show default)
[[ -z "$v4" && -z "$v6" ]]
request(){ podman exec --user dev "$name" curl --noproxy '' -x "$proxy" -fsS --max-time 20 https://example.com/ -o /dev/null; }
request
podman stop "$vpn" >/dev/null
restore(){ podman start "$vpn" >/dev/null; }
trap restore EXIT
# The proxy must remain reachable and explicitly reject both CONNECTs as unavailable,
# rather than treating a crashed proxy, curl, or podman exec as success.
for url in https://example.com/ https://1.1.1.1/; do
    code=$(podman exec --user dev "$name" curl --noproxy '' -x "$proxy" -ksS --max-time 35 -o /dev/null -w '%{http_connect}' "$url" 2>/dev/null || true)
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
