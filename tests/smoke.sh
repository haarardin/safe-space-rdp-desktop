#!/usr/bin/env bash
set -euo pipefail
PORT=${1:-3389}
NETWORK=${2:-safe-space-rdp-internal}
PROXY_IP=${3:-10.253.87.10}
MODE=${4:?expected mode required}
TRANSIT=${5:?transit network required}
UPLINK=${6:?uplink network required}
VPN_UPLINK=${7:?VPN uplink network required}
RDP_BIND_ADDRESS=${8:?RDP bind address required}
shift 8
[[ $# -gt 0 ]]
[[ $MODE == direct || $MODE == vpn || $MODE == split || $MODE == offline ]]
NAME=safe-space-rdp-desktop
PEER=safe-space-test-$$
cleanup(){ podman rm -f "$PEER" >/dev/null 2>&1 || true; }
trap cleanup EXIT
run(){ podman exec --user dev "$NAME" "$@"; }
[[ $(podman network inspect -f '{{.Internal}}' "$NETWORK") == true ]]
python3 scripts/dns-isolation.py "$NAME" "$NETWORK"
podman inspect -f '{{json .NetworkSettings.Networks}}' "$NAME" | python3 -c 'import json,sys; assert set(json.load(sys.stdin))=={sys.argv[1]}' "$NETWORK"
v4=$(run ip -4 route show default)
v6=$(run ip -6 route show default)
[[ -z "$v4" && -z "$v6" ]]
# Test the configured host listener and source policy.
python3 tests/rdp-handshake.py "$RDP_BIND_ADDRESS" "$PORT" "$@"
# Exit 0 from curl can mean an HTTP error, not network denial.
direct_fail(){
    if run curl --noproxy '*' -ksS --connect-timeout 3 --max-time 5 "$1" -o /dev/null 2>/dev/null; then
        echo "FAIL: direct destination $1 reachable" >&2; exit 1
    fi
}
# A successful TCP handshake is a leak even if HTTP/TLS fails.
run python3 -c '
import socket,sys
for host,port in [("1.1.1.1",443),("169.254.169.254",80),("192.168.1.1",80)]:
    try:
        s=socket.create_connection((host,port),2)
    except OSError:
        continue
    s.close()
    sys.exit("Unexpected direct TCP connection: "+host)
try:
    socket.getaddrinfo("example.com.",443,socket.AF_INET)
except socket.gaierror:
    pass
else:
    sys.exit("External DNS resolved on internal network")
'
direct_fail https://1.1.1.1/
direct_fail http://169.254.169.254/
if [[ -n ${LAN_TEST_URL:-} ]]; then
    curl --noproxy '*' -ksS --max-time 5 "$LAN_TEST_URL" -o /dev/null
    direct_fail "$LAN_TEST_URL"
fi
proxy="http://$PROXY_IP:3128"
if [[ $MODE != offline ]]; then
    [[ $(podman inspect -f '{{.State.Running}}' safe-space-egress) == true ]]
    [[ $(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' safe-space-egress | grep -Fx "MODE=$MODE") == "MODE=$MODE" ]]
    others=("$UPLINK")
    if [[ $MODE == vpn || $MODE == split ]]; then
        others=("$TRANSIT")
        if [[ $MODE == split ]]; then others+=("$UPLINK"); fi
        [[ $(podman inspect -f '{{.State.Running}}' safe-space-vpn) == true ]]
        podman inspect -f '{{json .NetworkSettings.Networks}}' safe-space-vpn | python3 -c 'import json,sys; assert set(json.load(sys.stdin))==set(sys.argv[1:])' "$TRANSIT" "$VPN_UPLINK"
        proxy_v4=$(podman exec safe-space-egress ip -4 route show default)
        proxy_v6=$(podman exec safe-space-egress ip -6 route show default)
        if [[ $MODE == vpn ]]; then [[ -z "$proxy_v4" && -z "$proxy_v6" ]]; fi
    fi
    podman inspect -f '{{json .NetworkSettings.Networks}}' safe-space-egress | python3 -c 'import json,sys; assert set(json.load(sys.stdin))==set(sys.argv[1:])' "$NETWORK" "${others[@]}"
    if [[ $MODE == split ]]; then
        actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' safe-space-egress)
        protected=$(sed -n 's/^VPN_SPLIT_PROBE=//p' <<<"$actual")
        direct=$(sed -n 's/^DIRECT_SPLIT_PROBE=//p' <<<"$actual")
        python3 scripts/split-topology.py safe-space-egress "$UPLINK" "${direct:-1.1.1.1:443}"
        if [[ -n "$protected" && -n "$direct" ]]; then
            python3 scripts/split-health.py "$PROXY_IP" "$protected" "$(sed -n 's/^VPN_SPLIT_TLS_NAME=//p' <<<"$actual")"
            python3 scripts/split-health.py "$PROXY_IP" "$direct" "$(sed -n 's/^DIRECT_SPLIT_TLS_NAME=//p' <<<"$actual")"
        else
            echo "SKIP: per-route split TCP probes not configured"
        fi
    fi
    run curl --noproxy '' -x "$proxy" -fsS --max-time 30 https://example.com/ -o /dev/null
    for ip in 127.0.0.1 192.168.1.1 169.254.169.254 100.64.0.1; do
        [[ $(run curl --noproxy '' -x "$proxy" -sS -o /dev/null -w '%{http_code}' --max-time 10 "http://$ip/") == 403 ]]
        [[ $(run curl --noproxy '' -x "$proxy" -ksS -o /dev/null -w '%{http_connect}' --max-time 10 "https://$ip/" 2>/dev/null || true) == 403 ]]
    done
else
    for name in safe-space-egress safe-space-vpn; do
        if podman container exists "$name"; then echo "Unexpected container in offline mode: $name" >&2; exit 1
        else rc=$?; [[ $rc == 1 ]]; fi
    done
    if run curl --noproxy '' -x "$proxy" -ksS --max-time 5 https://example.com/ -o /dev/null 2>/dev/null; then
        echo "FAIL: offline proxy reachable" >&2; exit 1
    fi
fi
run go version
run gst-inspect-1.0 webrtcbin >/dev/null
podman run -d --name "$PEER" --network "$NETWORK" --user dev --cap-drop ALL \
    --security-opt no-new-privileges --entrypoint python3 localhost/safe-space-rdp-desktop:local \
    -m http.server 18080 --bind 0.0.0.0 >/dev/null
peer_ip=$(podman inspect -f "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}" "$PEER")
for ((i=0;i<20;i++)); do
    if run curl --noproxy '*' -fsS --max-time 2 "http://$peer_ip:18080/" >/dev/null; then break; fi
    sleep 1
done
run curl --noproxy '*' -fsS --max-time 5 "http://$peer_ip:18080/" >/dev/null
# A peer must not be able to connect to the XRDP service.
peer_target=$(podman inspect -f "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}" "$NAME")
podman exec "$PEER" python3 -c 'import socket,sys; s=socket.socket(); s.settimeout(3); rc=s.connect_ex((sys.argv[1],3389)); s.close(); assert rc != 0, "RDP exposed to peer"' "$peer_target"
python3 tests/lan-canary.py "$MODE" "$proxy"
echo "PASS: configured RDP listener check, direct egress denial, proxy mode, Go/GStreamer and internal peers"
