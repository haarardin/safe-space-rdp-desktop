#!/usr/bin/env bash
set -euo pipefail
secret=/run/secrets/rdp-password-hash
[[ -s "$secret" ]] || { echo "Missing RDP password hash" >&2; exit 1; }
hash=$(cat "$secret")
[[ "$hash" == '$6$'* ]] || { echo "Invalid password hash" >&2; exit 1; }
printf 'dev:%s\n' "$hash" | chpasswd -e
unset hash
# Validated by the trusted host launcher; no automatic peer DNS service.
if [[ -n ${SAFE_PEER_HOSTS:-} ]]; then printf "\n%s\n" "$SAFE_PEER_HOSTS" >> /etc/hosts; fi
# PAM sessions and GUI applications must receive the proxy even if sesman
# does not preserve the service process environment.
[[ "${SAFE_PROXY_IP:-}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 1
proxy="http://$SAFE_PROXY_IP:3128"
printf 'HTTP_PROXY="%s"\nHTTPS_PROXY="%s"\nhttp_proxy="%s"\nhttps_proxy="%s"\nNO_PROXY="%s"\nno_proxy="%s"\n' \
    "$proxy" "$proxy" "$proxy" "$proxy" "${NO_PROXY:-localhost,127.0.0.1}" "${NO_PROXY:-localhost,127.0.0.1}" >/etc/environment
mkdir -p /etc/firefox/policies
printf '{"policies":{"Proxy":{"Mode":"manual","HTTPProxy":"%s:3128","SSLProxy":"%s:3128","Passthrough":"localhost,127.0.0.1,::1","Locked":true},"DisableFirefoxStudies":true}}\n' "$SAFE_PROXY_IP" "$SAFE_PROXY_IP" >/etc/firefox/policies/policies.json
# Chromium's desktop proxy discovery is not guaranteed to use shell env.
# Keep the same filtered proxy for HTTP and HTTPS; do not disable its sandbox.
if command -v chromium >/dev/null 2>&1; then
    install -d -m 0755 /etc/chromium/policies/managed
    printf '{"ProxySettings":{"ProxyMode":"fixed_servers","ProxyServer":"http://%s:3128","ProxyBypassList":"localhost,127.0.0.1,[::1]"},"QuicAllowed":false}\n' "$SAFE_PROXY_IP" >/etc/chromium/policies/managed/safe-space.json
    chmod 0644 /etc/chromium/policies/managed/safe-space.json
fi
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
wait -n "$sesman" "$server" || true
# An essential daemon exiting, even successfully, is a service failure.
echo "XRDP or sesman exited" >&2
exit 1
