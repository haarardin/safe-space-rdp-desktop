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
trap 'podman start "$vpn" >/dev/null' EXIT
if request; then echo "FAIL: proxy works after VPN stops" >&2; exit 1; fi
# Literal IP avoids relying solely on DNS failure.
if podman exec --user dev "$name" curl --noproxy '' -x "$proxy" -kfsS --max-time 10 https://1.1.1.1/ -o /dev/null; then
    echo "FAIL: numeric IP works after VPN stops" >&2; exit 1
fi
echo "PASS: VPN interruption blocks DNS and numeric-IP egress without fallback. Adapter will be restarted."
