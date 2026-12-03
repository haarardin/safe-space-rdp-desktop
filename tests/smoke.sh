#!/usr/bin/env bash
# Run only on a trusted host with the desktop already started.
set -euo pipefail
P=(sudo podman)
NAME=safe-space-rdp-desktop
NETWORK=safe-space-rdp
PORT=${1:-3389}
PEER="safe-space-test-$$"
cleanup() { "${P[@]}" rm -f "$PEER" >/dev/null 2>&1 || true; }
trap cleanup EXIT
run() { "${P[@]}" exec --user dev "$NAME" "$@"; }
sudo nft list table inet safe_space_rdp >/dev/null
for ((i=0;i<30;i++)); do
    nc -z 127.0.0.1 "$PORT" && break
    sleep 1
done
nc -z 127.0.0.1 "$PORT"
run curl --fail --max-time 20 https://deb.debian.org/ -o /dev/null
run go version
run gst-inspect-1.0 webrtcbin >/dev/null
"${P[@]}" run -d --name "$PEER" --network "$NETWORK" --user dev \
    --cap-drop ALL --security-opt no-new-privileges \
    --entrypoint python3 localhost/safe-space-rdp-desktop:local \
    -m http.server 18080 --bind 0.0.0.0 >/dev/null
for ((i=0;i<20;i++)); do
    if run curl -fsS --max-time 2 "http://$PEER:18080/" >/dev/null; then break; fi
    sleep 1
done
run curl -fsS --max-time 5 "http://$PEER:18080/" >/dev/null
# Use a real host listener, not an arbitrary closed port.
python3 -m http.server 18081 --bind 10.253.87.1 >/dev/null 2>&1 &
canary=$!
trap 'kill "$canary" 2>/dev/null || true; cleanup' EXIT
sleep 1
kill -0 "$canary"
curl -fsS --max-time 3 http://10.253.87.1:18081/ >/dev/null
if run curl -fsS --max-time 3 http://10.253.87.1:18081/ >/dev/null 2>&1; then
    echo "FAIL: host service reachable from desktop" >&2; exit 1
fi
if [[ -n "${LAN_TEST_URL:-}" ]]; then
    curl -fsS --max-time 5 "$LAN_TEST_URL" >/dev/null
    if run curl -fsS --max-time 5 "$LAN_TEST_URL" >/dev/null 2>&1; then
        echo "FAIL: LAN test URL reachable from desktop" >&2; exit 1
    fi
    echo "PASS: LAN test URL blocked."
fi
echo "PASS: local RDP TCP, internet, Go, GStreamer, peer DNS/HTTP, host listener blocked."
echo "Still test a known reachable LAN service and RDP microphone/speaker interactively."
