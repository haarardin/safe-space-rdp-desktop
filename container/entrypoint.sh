#!/usr/bin/env bash
set -euo pipefail
secret=/run/secrets/rdp-password-hash
[[ -s "$secret" ]] || { echo "Missing RDP password hash" >&2; exit 1; }
hash=$(cat "$secret")
[[ "$hash" == '$6$'* ]] || { echo "Invalid password hash" >&2; exit 1; }
usermod -p "$hash" dev
unset hash
uid=$(id -u dev)
gid=$(id -g dev)
# Never recursively chown a host bind mount.
[[ $(stat -c %u /home/dev) == "$uid" && $(stat -c %g /home/dev) == "$gid" ]] || {
    echo "/home/dev must be owned by $uid:$gid" >&2; exit 1;
}
install -d -m 0700 -o "$uid" -g "$gid" "/run/user/$uid"
install -d -m 0755 /run/xrdp /run/dbus
install -d -m 1777 /tmp/.X11-unix
chmod 1777 /tmp/.X11-unix
# Fresh certificate per container start. Do not bake private keys into the image.
umask 077
openssl req -x509 -newkey rsa:3072 -nodes -days 365 -subj /CN=safe-space-rdp \
    -keyout /run/xrdp/safe-space.key -out /run/xrdp/safe-space.crt 2>/dev/null
chown root:xrdp /run/xrdp/safe-space.key
chmod 0640 /run/xrdp/safe-space.key
chmod 0644 /run/xrdp/safe-space.crt
umask 022
# Use Debian's packaged socket setup instead of guessing its ownership/mode.
sh /usr/share/xrdp/socksetup
dbus-daemon --system --fork --nopidfile
xrdp-sesman --nodaemon &
sesman=$!
xrdp --nodaemon &
server=$!
cleanup() {
    kill "$server" "$sesman" 2>/dev/null || true
    wait "$server" "$sesman" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
# Both daemons are essential; stop the container if either dies.
wait -n "$sesman" "$server"
