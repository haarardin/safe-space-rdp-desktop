#!/usr/bin/env bash
set -euo pipefail
# No systemd user session inside this container.
pipewire &
pw=$!
pulse= wp=
cleanup() {
    for pid in "${pulse:-}" "${wp:-}" "$pw"; do
        [[ -z "$pid" ]] || kill "$pid" 2>/dev/null || true
    done
    wait 2>/dev/null || true
}
trap cleanup EXIT
for ((i=0;i<100;i++)); do
    [[ -S "$XDG_RUNTIME_DIR/pipewire-0" ]] && break
    sleep .1
done
[[ -S "$XDG_RUNTIME_DIR/pipewire-0" ]] || { echo "PipeWire startup failed" >&2; exit 1; }
pipewire-pulse &
pulse=$!
wireplumber &
wp=$!
for ((i=0;i<100;i++)); do
    pactl info >/dev/null 2>&1 && break
    sleep .1
done
pactl info >/dev/null
# pipewire-module-xrdp installs an XDG autostart entry. XFCE will load it
# with the XRDP_SESSION/XRDP_SOCKET_PATH inherited from sesman.
startxfce4
