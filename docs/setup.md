# Deployment and acceptance testing (Debian 13, VPN first)

This guide uses a Debian 13 server at **192.168.88.240**, a Remmina client on
192.168.88.0/24, and the bundled experimental AmneziaWG SOCKS5 adapter.
Use your actual addresses and VPN credentials. The project is still a draft;
run the acceptance tests before mounting sensitive data. This guide does not
require testing direct internet mode first.

## 1. Host prerequisites

On the Debian server, install dependencies (only package installation needs sudo):

```bash
sudo apt update
sudo apt install -y git make util-linux podman netavark aardvark-dns uidmap \
    slirp4netns passt iproute2 python3 openssl curl netcat-openbsd
```

All subsequent Podman and Make commands must run as the same regular user,
not root. The host can be headless; Remmina is installed on the client.

```bash
podman --remote=false version
podman --remote=false info --format 'Rootless: {{.Host.Security.Rootless}}; network: {{.Host.NetworkBackend}}'
grep "^$(id -un):" /etc/subuid
grep "^$(id -un):" /etc/subgid
systemctl --user show-environment
ip -br -4 addr
ip -4 route show table all
podman --remote=false network ls
ss -lntp
```

Expect rootless=true, netavark, allocated subordinate UID/GID ranges and a
working user systemd instance. Ensure 192.168.88.240 belongs to the host,
TCP 3389 is free, and the three private /24 networks below do not overlap
existing host routes or Podman networks. For SSH/headless operation, enable
linger if you need the user service to remain active after logout:

```bash
sudo loginctl enable-linger "$(id -un)"
```

This does not configure automatic startup after reboot. Use a fresh login
session if systemctl --user cannot reach the user bus. Do not invent a
runtime directory or switch to sudo Podman to work around that failure.

## 2. Checkout

While PR #1 is not merged, checkout the development branch explicitly:

```bash
git clone --branch feat/debian-rdp-workstation \
    https://github.com/haarardin/safe-space-rdp-desktop.git
cd safe-space-rdp-desktop
git status --short
make help
cp -n config.example.sh config.sh
```

For an existing checkout, review local changes first, then use git fetch,
git switch feat/debian-rdp-workstation and git pull --ff-only. Do not overwrite
your existing config.sh or local data. Run all Make targets from the checkout.
The Makefile does not need the earlier manual rdp-restart correction.

## 3. Prepare the VPN profile

Export a dedicated AmneziaWG profile from AmneziaVPN. Prefer a separate VPN
peer/key for this workstation, rather than simultaneously using the same peer
credentials on another device. Keep the profile outside the repository:

```bash
install -d -m 0700 "$HOME/.config/safe-space"
# Replace /path/to/exported/awg.conf with your actual exported file:
install -m 0600 /path/to/exported/awg.conf "$HOME/.config/safe-space/awg.conf"
```

Use a full-tunnel IPv4 profile (AllowedIPs = 0.0.0.0/0 in the peer section)
with a public numeric Endpoint if possible. Keep the original AmneziaWG
parameters and keys. For a .vpn export, save it with that extension and set
VPN_CONFIG accordingly. The third-party adapter accepts .conf and .vpn
content, but compatibility with the actual protocol/profile/server needs
local testing. No host VPN or TUN device is needed for this adapter.
Do not paste private keys into issues, logs, or chat. Image builds use
host-trusted build networking; the VPN policy applies at runtime, not to
image downloads or APT during build.

## 4. Set config.sh

Edit the existing file rather than appending duplicate settings. A complete
example for this server:

```bash
RDP_BIND_ADDRESS="192.168.88.240"
RDP_PORT=3389
RDP_ALLOWED_CIDRS=(
    "192.168.88.0/24"
    # "192.168.89.0/24"
    # "10.10.0.50/32"
)

CPUS=6
MEMORY=8g
SHM_SIZE=2g
DATA_DIR=./data

INTERNAL_SUBNET=10.253.87.0/24
TRANSIT_SUBNET=10.253.88.0/24
UPLINK_SUBNET=10.253.89.0/24

EGRESS_MODE=vpn
DNS_IP=1.1.1.1
EXTRA_BLOCK_CIDRS=()

VPN_PROVIDER=amnezia
VPN_CONFIG="$HOME/.config/safe-space/awg.conf"
VPN_IMAGE=localhost/safe-space-amnezia:local
VPN_ARGS=()

MOUNTS=()
```

Adjust CPU/memory to the server. Add only client CIDRs that should connect;
the allowlist controls ingress, not desktop egress. A specific bind address
only listens on that IP. 0.0.0.0 is a wildcard bind, not a valid allowlist CIDR.
The host's firewall must already permit the intended connections, and no
router WAN port forwarding should be configured. For SSH-only RDP instead,
use 127.0.0.1 and the allowlist 127.0.0.1/32, then tunnel with
ssh -N -L 13389:127.0.0.1:3389 user@192.168.88.240 and connect to
127.0.0.1:13389. Do not expose RDP to the public internet.

Validate the configuration syntax and check that the profile is readable
without printing its contents:

```bash
bash -n config.sh
( source config.sh; test -r "$VPN_CONFIG" && test -s "$VPN_CONFIG" )
```

## 5. Build and start the full VPN scheme

Optionally add packages to packages/extra.txt before building. Run:

```bash
make build
make vpn-build
make password
make up
make status
make vpn-status
make fingerprint
ss -lntp | grep ':3389'
```

Use an RDP password of at least 12 characters. If a password is already
configured, skip make password (changing it requires the desktop stopped).
The expected running containers are safe-space-rdp-desktop,
safe-space-egress and safe-space-vpn. Expected relay address:
192.168.88.240:3389. The VPN probe should print "VPN-only HTTPS probe passed".
This proves a successful HTTPS request through the configured topology, not
that the exit IP belongs to your provider. Check the exit IP independently.

If make up reports a failed HTTPS probe after starting the desktop, the
desktop/RDP may still be available; check make status and logs. A failed
network startup earlier can roll back the containers. Never use direct mode
to work around a failed VPN when VPN-only access is required. To start the
desktop without a working VPN for diagnosis, set EGRESS_MODE=offline,
run make up, and later make vpn-on. Restore EGRESS_MODE=vpn in config.sh
for VPN-first subsequent startups.

## 6. Connect from the client

On a Debian client (not required on the server):

```bash
sudo apt install remmina remmina-plugin-rdp
```

| Remmina setting | Value |
|---|---|
| Protocol | RDP |
| Server | 192.168.88.240:3389 |
| Username | dev |
| Password | From make password |
| Domain | Empty |
| Resolution | Dynamic |
| Security | TLS or Negotiate |
| Sound | Local |
| Microphone | sys:pulse |

Verify the server certificate against make fingerprint before accepting it.
The self-signed certificate is regenerated when the desktop is recreated.
Select Xorg if presented with an XRDP login screen. Option labels vary by
Remmina/FreeRDP version. TLS negotiation in CI does not prove a graphical
login or audio redirection works.

## 7. Check VPN exit and isolation

From the host, with the desktop running:

```bash
make check CHECK_MODE=vpn
podman --remote=false exec --user dev safe-space-rdp-desktop \
    curl --noproxy '' -x http://10.253.87.10:3128 -fsS --max-time 35 https://api.ipify.org
echo
```

The IP should match the known VPN exit IP. The proxy address above assumes
the example INTERNAL_SUBNET; use index 10 of your configured subnet if
different. This public IP lookup contacts a third-party service. Compare
with your expected VPN exit without enabling direct mode in the desktop.

The built-in smoke test checks RDP negotiation, no default routes, external
DNS denial, LAN denial, proxy policy and internal peers. For a real router
service reachable from the host, optionally run:

```bash
LAN_TEST_URL=http://192.168.88.1 make check CHECK_MODE=vpn
```

Use the actual reachable HTTP(S) URL. If the router has no listening web
service, omit LAN_TEST_URL; the smoke test also starts a real host listener.

Check the network attachments:

```bash
for name in safe-space-rdp-desktop safe-space-egress safe-space-vpn; do
    echo "$name"
    podman --remote=false inspect -f '{{json .NetworkSettings.Networks}}' "$name"
done
podman --remote=false exec safe-space-rdp-desktop ip -4 route show default
```

Expected desktop = internal only; proxy = internal + transit; adapter =
transit + uplink. Both desktop and proxy must lack IPv4 and IPv6 default
routes in VPN mode. Use these additional commands:

```bash
podman --remote=false exec safe-space-rdp-desktop ip -6 route show default
podman --remote=false exec safe-space-egress ip -4 route show default
podman --remote=false exec safe-space-egress ip -6 route show default
```

From an RDP terminal, verify that bypass attempts fail:

```bash
curl --noproxy '*' --connect-timeout 3 --max-time 8 https://1.1.1.1/
getent ahostsv4 example.com
nc -vz -w 3 192.168.88.1 80
curl --noproxy '' -x http://10.253.87.10:3128 -I http://192.168.88.1/
```

Expect direct TCP/DNS failures and HTTP 403 from the proxy for private
destinations. An arbitrary closed LAN port is not a meaningful positive
control; test services known to be listening or use the smoke test's canary.

## 8. VPN control without restarting RDP

Keep Remmina connected. Execute on the server, or over SSH as the same
regular Podman user:

```bash
before=$(podman --remote=false inspect -f '{{.Id}} {{.State.StartedAt}}' safe-space-rdp-desktop)

make vpn-off
make vpn-status
make check CHECK_MODE=offline

make vpn-on
make vpn-status
make check CHECK_MODE=vpn

after=$(podman --remote=false inspect -f '{{.Id}} {{.State.StartedAt}}' safe-space-rdp-desktop)
test "$before" = "$after" && echo "PASS: desktop was not restarted"
```

Verify web access fails while offline and returns through the expected VPN
exit afterward. RDP and internal peer services should remain available.
The off command stops/removes proxy and VPN rather than falling back to
direct internet. VPN state is runtime-only; make up/egress reapplies
EGRESS_MODE. If a mutating command holds the lifecycle lock, retry once it
finishes; connectivity probes do not hold that lock. Never use make up as a
VPN toggle because it recreates the desktop.

Example from a separate computer (replace user and checkout path):

```bash
ssh user@192.168.88.240 'cd ~/safe-space-rdp-desktop && make vpn-off'
ssh user@192.168.88.240 'cd ~/safe-space-rdp-desktop && make vpn-on'
ssh user@192.168.88.240 'cd ~/safe-space-rdp-desktop && make vpn-status'
```

## 9. Unexpected VPN loss (fail-closed test)

Save any work that depends on internet access and keep the RDP session open.

```bash
make check-vpn
```

The test stops the adapter, requires explicit HTTP CONNECT 502 responses
for domain and numeric-IP requests, restarts the adapter and checks
recovery. RDP should remain connected. If recovery fails, inspect the logs
and use make vpn-on to rebuild egress or make vpn-off to stay offline.
This test deliberately interrupts network connections.

## 10. Audio and development checks

Run these in the actual graphical RDP terminal, not make shell:

```bash
wpctl status
pactl list short sources
pactl list short sinks
gst-launch-1.0 -e pulsesrc ! audioconvert ! audioresample ! wavenc ! filesink location=/tmp/mic.wav
# Speak, then Ctrl-C; play back the recording:
gst-launch-1.0 filesrc location=/tmp/mic.wav ! wavparse ! audioconvert ! pulsesink
go version
gst-inspect-1.0 webrtcbin
```

Check that the recorded sound is your microphone rather than a monitor
source. Repeat audio in offline mode. If needed, use pavucontrol to inspect
the actual source/sink. Test rendering with
gst-launch-1.0 videotestsrc ! videoconvert ! autovideosink.
Audio transport is via RDP, not native external UDP.

## 11. Storage and trusted peers

DATA_DIR contains home (RW), workspace (RW) and references (RO).
Create a test file in /home/dev and /workspace, save work, then run
make build-desktop and make up. Reconnect and verify both files persist.
Do not mount credentials or the host's whole home. Example additional mounts
in config.sh (create the directories on the host first):

```bash
MOUNTS=(
    "$HOME/safe-space-test/project|/mnt/project|rw"
    "$HOME/safe-space-test/reference|/mnt/reference|ro"
)
```

Changes to mounts require make up. Verify that writes to /mnt/project work,
and writes to /mnt/reference fail. Use disposable files.

An optional unauthenticated Redis test peer, attached only to the internal
network, can be started on the host:

```bash
podman --remote=false run -d --name safe-redis --network safe-space-rdp-internal \
    --cap-drop NET_RAW --security-opt no-new-privileges docker.io/library/redis:7-alpine
# From the desktop: redis-cli -h safe-redis ping (expect PONG)
# Remove from host after test:
podman --remote=false rm -f safe-redis
```

Never publish peer ports or dual-home untrusted peers. Pulling the peer
image is a host operation, not desktop VPN traffic.

## 12. Stop, diagnose, and acceptance criteria

```bash
make status
podman --remote=false logs --tail 100 safe-space-rdp-desktop
podman --remote=false logs --tail 100 safe-space-egress
podman --remote=false logs --tail 100 safe-space-vpn
journalctl --user -u safe-space-rdp-relay.service --no-pager -n 100
```

Only collect logs for containers that exist. Redact secrets before sharing.
For network conflicts inspect host routes and Podman networks. For a cleanup
permission error inspect installed Podman/netavark/passt/AppArmor versions and
kernel audit messages (see README troubleshooting). Do not reset Podman,
disable AppArmor, or remove unrelated containers/networks.

If runc reports a read-only filesystem error while mounting /run/secrets/vpn-config, update the checkout and rebuild the VPN adapter with make vpn-build before make up. The new image pre-creates an empty mount point at /etc/safe-space/vpn-config, and the launcher uses an absolute secret target. Do not remove --read-only. Custom providers must pre-create the same mount point. No VPN credentials are baked into images.

If secret creation fails, check podman version and the exact error. Some older Podman releases fail with secret create --replace for a nonexistent secret; the project now uses plain create for first-time secrets. Do not remove unrelated secrets.

When finished, save work and run make down. It disconnects RDP and removes
the project's runtime containers; local storage, networks and secrets remain.
It reports failure if shutdown is incomplete. The desktop has no configured
automatic reboot startup.

Acceptance requires successful VPN exit verification, RDP graphical login
and allowed/denied client checks, microphone/playback, no direct or LAN
egress, offline and unexpected VPN loss tests, internal peer communication,
persistence, and clean shutdown. Static CI and a synthetic reject-only SOCKS
fixture are not substitutes for these local tests. The project supports
proxy-aware public IPv4 TCP traffic only, not native external UDP, QUIC,
raw SIP/RTP/STUN/TURN UDP or general IP routing. See the README for the
trust boundary and custom VPN adapter contract.

## Split tunneling by destination IPv4 CIDR

Split mode is explicitly opt-in. The desktop still has only the internal
network, and cannot dial external hosts directly. The trusted filtering
proxy joins internal, transit and uplink; the VPN adapter joins transit
and uplink. This is a different trust boundary from full VPN mode, where
the proxy has no uplink/default route.

In config.sh (example test ranges, replace with your actual destinations):

```bash
EGRESS_MODE=split
VPN_SPLIT_CIDRS=(
    "8.8.8.8/32"
    "8.8.4.0/24"
)
VPN_SPLIT_PROBE="8.8.8.8:443"
DIRECT_SPLIT_PROBE="1.1.1.1:443"
DNS_IP=1.1.1.1
```

Specify canonical IPv4 CIDRs, using /32 for a single address. Empty lists,
IPv6, malformed CIDRs and /0 are rejected (use vpn for full tunnel).
Both probe endpoints must be permitted public numeric IP:port values,
reachable inside and outside the VPN list respectively. LAN/host/reserved
destination blocks always take precedence. No changes to the VPN profile
are required; keep the AmneziaWG peer profile full tunnel.

The proxy resolves names using TCP DNS and validates all A answers before
selecting a numeric destination. Mixed public/private answers are denied.
If any vetted A record matches a VPN CIDR, prefer a matching address; no
retry through direct internet if the VPN path fails. Other public IPv4
destinations use the direct host uplink (which may itself be subject to a
host VPN). DNS traffic follows the CIDR policy for DNS_IP: by default the
example resolver is direct, and DNS queries including VPN-site names can
be visible to it. Include the resolver's /32 in the VPN list to send DNS
through the VPN; in that case VPN failure can also prevent new hostname
resolution for direct sites. CIDRs are IP rules, not domain rules:
CDN addresses change and aliases may have different IPs. No UDP/IPv6 support.

```bash
make build-egress
make egress-split
make vpn-status
make check CHECK_MODE=split
make check-vpn
```

The first command rebuilds only the proxy image. Applying split mode
recreates egress containers, not the desktop or RDP relay. In split
mode the kill-switch test requires a 502 for the selected numeric endpoint
while a nonselected numeric endpoint must keep returning CONNECT 200,
then checks recovery. Split startup and tests also verify the direct probe route uses the uplink source address and there is no IPv6 default route. A stopped VPN adapter is reported as degraded, even if the direct probe succeeds. The numeric TCP probes establish reachability, not
an exit-IP attestation. Verify actual route externally with controlled
public endpoints or VPN server-side observations; a single IP-check
website only demonstrates the route chosen for that site's IP.

make vpn-on respects EGRESS_MODE=split, otherwise enables full VPN.
make vpn-off still disables ALL external internet (offline), not just
the VPN; make egress-direct explicitly routes all allowed destinations
direct. make egress-vpn explicitly selects full VPN mode. Runtime switches
do not modify config.sh. If the adapter fails, selected IPs return 502
rather than falling back; unrelated numeric direct destinations remain
available once split mode is running. An initialization error rolls back
egress rather than starting an incomplete configuration.
