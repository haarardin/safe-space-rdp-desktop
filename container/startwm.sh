#!/bin/bash
set -e
unset SESSION_MANAGER DBUS_SESSION_BUS_ADDRESS
set -a
. /etc/environment
set +a
export XDG_RUNTIME_DIR="/run/user/$(id -u)"
export XDG_SESSION_TYPE=x11
export PATH="$HOME/go/bin:$HOME/.local/bin:$PATH"
exec dbus-run-session -- /usr/local/bin/safe-space-session
