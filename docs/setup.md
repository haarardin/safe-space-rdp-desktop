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

Existing deployments upgrading from DNS-enabled internal networks must perform the [one-time DNS migration](#one-time-migration-internal-dns-isolation) before startup.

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
with a public IPv4 or hostname Endpoint. Keep the original AmneziaWG
parameters and keys. For a .vpn export containing a vpn:// share URI, save
it and set VPN_CONFIG accordingly. The bundled Safe Space adapter uses the
pinned official AmneziaWG Go library and resolves hostname Endpoints via its
own uplink DNS before establishing the tunnel. It refreshes hostname
Endpoints on stale/missing handshakes when there is no recent receive
progress, and rechecks the peer before updating the address. Only IPv4
outer endpoints are supported. Blank optional profile fields are omitted;
invalid keys or duplicate identical AllowedIPs across peers are rejected. It never uses bootstrap DNS or a host TCP dialer for client
SOCKS requests. Compatibility with the actual profile/server needs local
testing. No host VPN or TUN device is needed.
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
VPN_UPLINK_SUBNET=10.253.90.0/24

EGRESS_MODE=vpn
VPN_SPLIT_CIDRS=()
DIRECT_SPLIT_CIDRS=()
VPN_SPLIT_PROBE=""
DIRECT_SPLIT_PROBE=""
DNS_IP=1.1.1.1
EXTRA_BLOCK_CIDRS=()

VPN_PROVIDER=amnezia
VPN_CONFIG="$HOME/.config/safe-space/awg.conf"
VPN_IMAGE=localhost/safe-space-amnezia:local
VPN_ARGS=()

PEER_HOSTS=()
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

This main walkthrough assumes both split lists are empty. To choose another policy, see [List-driven VPN routing](#list-driven-vpn-routing).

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
make check
podman --remote=false exec --user dev safe-space-rdp-desktop \
    curl --noproxy '' -x http://10.253.87.10:3128 -fsS --max-time 35 https://api.ipify.org
echo
```

In full VPN mode the IP should match the known VPN exit IP. In split mode the IP-check service uses whichever route its own IP matches; test both routes separately. The proxy address above assumes
the example INTERNAL_SUBNET; use index 10 of your configured subnet if
different. This public IP lookup contacts a third-party service. Compare
with your expected VPN exit without enabling direct mode in the desktop.

The built-in smoke test checks RDP negotiation, no default routes, external
DNS denial, LAN denial, proxy policy and internal peers. For a real router
service reachable from the host, optionally run:

```bash
LAN_TEST_URL=http://192.168.88.1 make check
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
transit + dedicated VPN uplink (`safe-space-rdp-vpn-uplink`). Both desktop and proxy must lack IPv4 and IPv6 default
routes in full VPN mode. A split-mode proxy additionally has the direct uplink; only the desktop must always lack a default route. Use these additional commands:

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
make check

after=$(podman --remote=false inspect -f '{{.Id}} {{.State.StartedAt}}' safe-space-rdp-desktop)
test "$before" = "$after" && echo "PASS: desktop was not restarted"
```

Verify web access fails while offline and returns via the configured full or split policy afterward. RDP and internal peer services should remain available.
The off command stops/removes proxy and VPN rather than falling back to
direct internet. VPN state is runtime-only; make up/egress reapplies
EGRESS_MODE and both split lists. If a mutating command holds the lifecycle lock, retry once it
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

In full VPN mode the test stops the adapter, requires HTTP CONNECT 502 for domain and numeric-IP requests, and checks recovery. In split mode configure both numeric probes; the test requires 502 for the VPN-routed probe and 200 for the direct probe, then checks recovery. RDP should remain connected. If recovery fails, inspect the logs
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

Internal DNS is deliberately disabled. Use a fixed IP, optionally with a trusted static alias (see migration below).

An optional unauthenticated Redis test peer, attached only to the internal network:

```bash
podman --remote=false run -d --name safe-redis --network safe-space-rdp-internal \
    --ip 10.253.87.20 --cap-drop NET_RAW --security-opt no-new-privileges docker.io/library/redis:7-alpine
# From the desktop: redis-cli -h 10.253.87.20 ping (expect PONG)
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

### Upgrading from the third-party amnezia-proxy image

Keep config.sh, the original VPN profile and all data. Rebuild only the
VPN adapter; the image name and Podman secret target are unchanged.

```bash
make vpn-build
make egress-vpn
# If the desktop is not running yet:
make up
```

If the desktop is already running, use `make vpn-on` instead of `make up`
to switch egress without restarting RDP. Startup waits for the bundled SOCKS
listener and records adapter logs before rollback on startup failures.
A listening SOCKS proxy alone is not a successful handshake; wait for
`last_handshake` and RX/TX counters in the logs (reported every minute),
run `make vpn-status`, verify exit IP/split routes and then `make check-vpn`.
No external VPN credentials are required by the Go loopback tests.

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



### One-time migration: internal DNS isolation

Earlier versions enabled Aardvark DNS on internal networks. Runtime CI
observed external hostname resolution from an isolated desktop, so the
internal and transit bridges now explicitly disable DNS. Desktop DNS is
pinned to loopback; all external name resolution is performed by the
filtering proxy. Internal services remain reachable by IP; automatic
Podman name discovery on these bridges is intentionally disabled.

For an existing deployment, save your work and disconnect RDP. Stop/remove
or detach any **additional project peers** from the two old networks first
(check their persistent storage and inspect attachments). Then run as the
regular Podman user:

```bash
git pull --ff-only
make down
podman network inspect safe-space-rdp-internal safe-space-rdp-transit
# If present, owned by this project, and unused:
podman network rm safe-space-rdp-internal
podman network rm safe-space-rdp-transit
make build
make up
```

Skip removal of a network if it does not exist. Do not use --force, prune,
system reset or delete unrelated networks. The launcher refuses old
DNS-enabled bridges rather than silently accepting them. The uplink
networks and persisted files/secrets do not need removal. The VPN image
does not need rebuilding for this change. New deployments skip migration.

Use a free fixed address on your configured INTERNAL_SUBNET for a trusted
peer, e.g. 10.253.87.20. Optionally add an explicit alias in config.sh:

```bash
PEER_HOSTS=("redis=10.253.87.20")
```

Aliases are installed at desktop creation; changing them requires make up.
Do not reuse the bridge gateway, proxy address, network or broadcast
address. The peer must actually be assigned the same IP. Use the actual IP
for clients that do not use the system hosts file.

```bash
podman run -d --name safe-redis --network safe-space-rdp-internal \
    --ip 10.253.87.20 --cap-drop NET_RAW --security-opt no-new-privileges \
    docker.io/library/redis:7-alpine
# Desktop: redis-cli -h 10.253.87.20 ping
# Or redis-cli -h redis ping with PEER_HOSTS applied.
```

The startup and smoke checks verify both the disabled network DNS flag
and actual lack of TCP/UDP DNS responses at the conventional bridge address,
any explicitly reported gateway, loopback and a public resolver. Gateway-less
internal networks (including Podman 5.4.2) are supported without adding a
gateway. The system resolver must also fail to resolve an external hostname.
A missing gateway or default route alone does not establish DNS isolation.


### Upgrade from the shared-uplink draft

The VPN adapter now uses its own outbound bridge
`safe-space-rdp-vpn-uplink`, default subnet `10.253.90.0/24`.
The original `safe-space-rdp-uplink` is reserved for direct proxy traffic.
All four configured subnets must be distinct and unused. If the new
default overlaps an existing network/host route, set VPN_UPLINK_SUBNET
to another unused private /24 in config.sh. Existing networks, credentials
and persistent data need not be deleted.

With the desktop running, apply the host-side networking change:
```bash
git pull --ff-only
make vpn-on
make vpn-status
make check
make check-vpn  # configure both probes for split mode
```
No image rebuild or desktop restart is needed solely for the uplink
change. Check both split directions again; a previous successful manual
test predates this change. CI's older Podman runtime lost direct
connectivity after adapter stop; the separate uplink is a mitigation,
not a confirmed upstream root-cause fix.

Keep VPN profiles outside the checkout. The desktop build context now
allowlists only its necessary build inputs; Git also ignores .config
directories and .conf/.vpn files. Already tracked secrets must be
removed and rotated if ever exposed. Never publish VPN credentials.

## List-driven VPN routing

Use `EGRESS_MODE=vpn`. The two mutually exclusive IPv4 CIDR lists determine
the effective runtime mode. The legacy `EGRESS_MODE=split` is an alias for
`vpn`; no separate selection is required.

| VPN_SPLIT_CIDRS | DIRECT_SPLIT_CIDRS | Result |
|---|---|---|
| empty | empty | Full VPN (proxy has no direct uplink) |
| nonempty | empty | Only listed IPs use VPN; other permitted IPs direct |
| empty | nonempty | Only listed IPs direct; all other permitted IPs use VPN |
| nonempty | nonempty | Configuration error before changing runtime state |

Example inclusion policy:

```bash
EGRESS_MODE=vpn
VPN_SPLIT_CIDRS=("8.8.8.8/32" "8.8.4.0/24")
DIRECT_SPLIT_CIDRS=()
VPN_SPLIT_PROBE="8.8.8.8:443"
DIRECT_SPLIT_PROBE="1.1.1.1:443"
```

Example exception policy:

```bash
EGRESS_MODE=vpn
VPN_SPLIT_CIDRS=()
DIRECT_SPLIT_CIDRS=("1.1.1.1/32")
VPN_SPLIT_PROBE="8.8.8.8:443"
DIRECT_SPLIT_PROBE="1.1.1.1:443"
```

Full VPN: set both lists to `()`. Probe values are ignored in full VPN.
The default unconfigured installation remains offline until VPN is enabled.
The two probe endpoints are optional as a pair; if omitted in split mode,
startup validates topology but does not claim both routes are reachable.
Configure a reachable numeric IP:port in each route for full acceptance
tests and `make check-vpn`. Clear or change stale probe settings when
changing lists. Invalid, noncanonical, IPv6 and /0 CIDRs and mismatched probes are rejected before switching. Blocked destinations also fail proxy startup.
LAN/host/reserved IP blocks override both lists. A hostname with multiple
permitted IPv4 answers prefers a VPN-routed answer; mixed public/private
answers are denied. DNS follows the same IP routing policy for DNS_IP.
With exception policy, DNS is VPN-routed unless explicitly excepted.
If the VPN fails, selected IPs never fall back to direct; direct numeric
destinations remain available in an already running split configuration.
Hostname resolution may fail when DNS requires VPN.

```bash
make build-egress  # once after upgrading code
make vpn-on        # apply both lists without recreating desktop
make vpn-status
make check         # uses effective configured mode
make check-vpn     # deliberately interrupts VPN; requires probes in split mode
```

`make egress`, `make egress-vpn`, and `make egress-split` also apply
the lists when VPN is enabled; `make vpn-off` still means all external
internet disabled. `make egress-direct` explicitly disables VPN routing.
For an explicit smoke test use CHECK_MODE=split when either list is
nonempty, or CHECK_MODE=vpn when both are empty. Runtime switches do
not rewrite config.sh. Full VPN retains the separate internal-only proxy
topology; split mode trusts the proxy with a direct uplink. No native
external UDP/IPv6 support. Direct traffic follows host routing (including
any host VPN). CIDRs are IP rules, not domain rules.
