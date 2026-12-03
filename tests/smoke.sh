#!/usr/bin/env bash
set -euo pipefail
PORT=${1:-3389}
NETWORK=${2:-safe-space-rdp-internal}
PROXY_IP=${3:-10.253.87.10}
NAME=safe-space-rdp-desktop
PEER=safe-space-test-$$
cleanup(){ podman rm -f "$PEER" >/dev/null 2>&1 || true; }
trap cleanup EXIT
run(){ podman exec --user dev "$NAME" "$@"; }
[[ $(podman network inspect -f '{{.Internal}}' "$NETWORK") == true ]]
podman inspect -f '{{json .NetworkSettings.Networks}}' "$NAME" | python3 -c 'import json,sys; assert set(json.load(sys.stdin))=={sys.argv[1]}' "$NETWORK"
v4=$(run ip -4 route show default)
v6=$(run ip -6 route show default)
[[ -z "$v4" && -z "$v6" ]]
# Actual RDP negotiation, not merely the host TCP relay accepting connections.
python3 - "$PORT" <<'PY'
import socket,sys,time
for i in range(30):
    try:
        with socket.create_connection(("127.0.0.1",int(sys.argv[1])),3) as s:
            s.sendall(bytes.fromhex("030000130ee000000000000100080003000000"))
            reply=s.recv(4)
            assert len(reply)==4 and reply[:2]==b"\x03\x00",reply
        break
    except (OSError,AssertionError):
        if i==29:raise
        time.sleep(1)
PY
# Exit 0 from curl can mean an HTTP error, not network denial.
direct_fail(){
    if run curl --noproxy '*' -ksS --connect-timeout 3 --max-time 5 "$1" -o /dev/null 2>/dev/null; then
        echo "FAIL: direct destination $1 reachable" >&2; exit 1
    fi
}
direct_fail https://1.1.1.1/
direct_fail http://169.254.169.254/
if [[ -n ${LAN_TEST_URL:-} ]]; then
    curl --noproxy '*' -ksS --max-time 5 "$LAN_TEST_URL" -o /dev/null
    direct_fail "$LAN_TEST_URL"
fi
proxy="http://$PROXY_IP:3128"
if podman inspect -f '{{.State.Running}}' safe-space-egress 2>/dev/null | grep -qx true; then
    run curl --noproxy '' -x "$proxy" -fsS --max-time 30 https://example.com/ -o /dev/null
    for ip in 127.0.0.1 192.168.1.1 169.254.169.254 100.64.0.1; do
        [[ $(run curl --noproxy '' -x "$proxy" -sS -o /dev/null -w '%{http_code}' --max-time 10 "http://$ip/") == 403 ]]
        [[ $(run curl --noproxy '' -x "$proxy" -ksS -o /dev/null -w '%{http_connect}' --max-time 10 "https://$ip/" 2>/dev/null || true) == 403 ]]
    done
else
    if run curl --noproxy '' -x "$proxy" -ksS --max-time 5 https://example.com/ -o /dev/null 2>/dev/null; then
        echo "FAIL: offline proxy reachable" >&2; exit 1
    fi
fi
run go version
run gst-inspect-1.0 webrtcbin >/dev/null
podman run -d --name "$PEER" --network "$NETWORK" --user dev --cap-drop ALL \
    --security-opt no-new-privileges --entrypoint python3 localhost/safe-space-rdp-desktop:local \
    -m http.server 18080 --bind 0.0.0.0 >/dev/null
for ((i=0;i<20;i++)); do
    if run curl --noproxy '*' -fsS --max-time 2 "http://$PEER:18080/" >/dev/null; then break; fi
    sleep 1
done
run curl --noproxy '*' -fsS --max-time 5 "http://$PEER:18080/" >/dev/null
echo "PASS: RDP negotiation, direct egress denial, proxy mode, Go/GStreamer and internal peers"
