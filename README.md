# Safe Space RDP Desktop

Rootless Podman workstation: Debian 13 + XFCE + XRDP, Remmina audio input/output, persistent storage, build-time package configuration. The runtime network follows [isolated-agent](https://github.com/haarardin/isolated-agent/blob/main/docs/network-isolation.md): the desktop has only an internal bridge, no default route and no external network attachment. No custom host nftables table, sudo Podman, or host firewall setup.

## Setup (VPN first)

Follow the [complete Debian 13 deployment and acceptance guide](docs/setup.md)
for host prerequisites, a LAN configuration for 192.168.88.240, importing
the AmneziaWG profile, audio and storage tests, and troubleshooting.

While PR #1 is open, clone its branch explicitly:

```bash
sudo apt update
sudo apt install -y git make util-linux podman netavark aardvark-dns uidmap \
    slirp4netns passt iproute2 python3 openssl curl netcat-openbsd
git clone --branch feat/debian-rdp-workstation https://github.com/haarardin/safe-space-rdp-desktop.git
cd safe-space-rdp-desktop
cp -n config.example.sh config.sh
```

Export a dedicated AmneziaWG profile outside the checkout, then edit
config.sh (see the guide for the full example):

```bash
RDP_BIND_ADDRESS=192.168.88.240
RDP_ALLOWED_CIDRS=("192.168.88.0/24")
EGRESS_MODE=vpn
VPN_PROVIDER=amnezia
VPN_CONFIG="$HOME/.config/safe-space/awg.conf"
```

Then run on the host (not inside the desktop):

```bash
make build
make vpn-build
make password
make up
make vpn-status
make fingerprint
make check CHECK_MODE=vpn
```

For daily use, `make vpn-off` disables external internet without restarting
RDP, `make vpn-on` restores VPN-only internet, and `make vpn-status` checks
connectivity. No direct internet test is required. Keep EGRESS_MODE=vpn for
VPN-first startup. Default unconfigured startup is offline.

Run as your regular user. Run `make help` to list targets. The Makefile declares the lifecycle explicitly; shared configuration and network/desktop/egress helpers are in scripts/. Mutating targets and live checks use a per-user lifecycle lock (also across checkouts). Rootless Podman and a working user systemd session are required. The desktop image runs XRDP/PAM services as container root (mapped to a subordinate host UID), while dev is mapped to your host UID/GID with keep-id. No privileged mode, NET_ADMIN, host networking, host Podman socket or host audio sockets.

Remmina (install remmina and remmina-plugin-rdp on the client): RDP, configured host address (192.168.88.240:3389 in the LAN example; 127.0.0.1:3389 by default), user dev, Xorg, dynamic resolution; Advanced sound local, microphone sys:pulse. Verify the TLS fingerprint before accepting the certificate; it changes on each container start. For remote use, SSH tunnel to host loopback. Drive redirection is disabled; clipboard is enabled.

RDP listens only on container loopback and is **not published from the internal network**. A host user systemd service runs a small IPv4 TCP relay that checks the client's source address against every configured CIDR before starting an unprivileged podman exec + nc to container localhost:3389. It exposes no host socket to the desktop and requires no additional network attachment. The default is host loopback only. TLS and RDP authentication still apply.

### LAN access (multiple source networks)

Set in config.sh, for example:

```bash
RDP_BIND_ADDRESS=192.168.88.240
RDP_PORT=3389
RDP_ALLOWED_CIDRS=(
    "192.168.88.0/24"
    "192.168.89.0/24"
    "10.10.0.50/32"
)
```

The bind address must exist on the server. Use 0.0.0.0 explicitly to listen on every IPv4 interface. CIDRs are combined with OR semantics; an empty list, invalid CIDR, IPv6 or 0.0.0.0/0 is rejected. Localhost is not implicitly allowed: include 127.0.0.1/32 if needed. The relay checks the actual TCP peer IP, not a header or forwarded address. Routed client subnets must be reachable and any existing host firewall must allow the port. NAT may change the observed source IP. Do not expose RDP to the public internet.

Apply changes without rebuilding or recreating the desktop:

```bash
make rdp-restart
```

This disconnects current RDP clients. Connect Remmina to 192.168.88.240:3389 and verify the TLS fingerprint. Alternatively, keep the default loopback binding and use SSH tunneling. The allowlist affects ingress only; the desktop cannot acquire a LAN route from this setting. A TCP handshake to the host listener may succeed before the userspace relay closes a denied connection; no RDP bytes are forwarded to XRDP for denied sources.

## Command reference

| Make target | Purpose |
|---|---|
| `make help` | Show available targets |
| `make build` | Build desktop and proxy |
| `make build-desktop`, `make build-egress` | Rebuild one image |
| `make vpn-build` | Build bundled VPN adapter |
| `make password` | Set RDP password (desktop must be stopped) |
| `make up` | Recreate desktop and apply configured egress mode |
| `make vpn-on`, `make vpn-off`, `make vpn-status` | Host VPN control without recreating desktop |
| `make rdp-restart` | Reload RDP listener (disconnects active RDP clients) |
| `make check CHECK_MODE=vpn` | Live smoke tests; use offline/direct for those modes |
| `make check-vpn` | Interrupt adapter and verify failure/recovery |
| `make status`, `make fingerprint`, `make shell` | Inspect runtime, TLS certificate or open shell |
| `make logs SERVICE=safe-space-vpn` | Follow selected container logs |
| `make down` | Stop runtime; preserve local data |

## Network modes

```text
direct:
  Remmina -> host allowlisted TCP relay -> podman exec -> XRDP
  desktop/peers [internal only] -> filtered HTTP CONNECT proxy -> uplink -> internet

vpn:
  desktop/peers [internal only] -> filtered HTTP CONNECT proxy
                                      |
                                [internal transit]
                                      |
                            VPN SOCKS5 adapter -> uplink -> VPN server

offline:
  desktop/peers [internal only]; no egress proxy or VPN
```

The desktop always joins only safe-space-rdp-internal. No ports are published by containers. A dedicated transit network is internal and never joined by the desktop. In direct mode the gateway alone has the uplink; in VPN mode the gateway has only the two internal networks, while the VPN adapter alone has the uplink. The gateway binds its listener only to its desktop-side IPv4 address. The VPN adapter must bind SOCKS5 to its transit address only. All bridges are created with isolate=true; the launcher validates driver, internal flag, IPv6 disabled, exact private /24, labels and overlap. Never silently reuse an old unrestricted bridge.

```bash
make egress-offline
make egress-direct
make egress-vpn
```

Switching replaces only the egress containers, not the desktop or RDP session. Existing external connections break when switching. The secure default is offline; select direct explicitly only when intended. The selected EGRESS_MODE in config.sh is used on the next `make up` (or `make egress`). Set it to vpn to retain VPN-only startup; a failed VPN start never falls back to direct. No automatic container restart is configured.

The Go proxy implements HTTP forwarding and CONNECT for public IPv4 TCP. It denies special-use IPv4, private LAN, CGNAT, link-local and host route destinations; all IPv6 is denied. It resolves DNS over TCP using a public numeric resolver and rejects any mixed public/private A answer, then dials only the validated numeric IP. In VPN mode both DNS and application connections use the same SOCKS5 transport; no direct dial fallback is implemented. No HTTP proxy environment is inherited by the egress containers. GUI Firefox policy, PAM environment and shell proxy variables are configured; NO_PROXY includes common local peer names. For other native peer tools explicitly bypass the proxy. This is intentionally proxy-only egress: arbitrary UDP, QUIC, raw SIP/RTP/STUN/TURN UDP, ICMP and non-proxy-aware applications cannot reach the internet. Native TCP/UDP between trusted internal peers is still possible. A separate routed VPN mode for general IP/UDP traffic is not implemented.

The host routes are snapshotted for the destination denylist when egress starts. Re-run the same egress mode after routing changes, or go offline before changing routes. Wide VPN split-default routes can intentionally deny internet; choose an appropriate configuration. EXTRA_BLOCK_CIDRS can include router WAN addresses and other site-specific destinations. Proxy protection is not a guarantee against public relays, malicious trusted peers or kernel/runtime vulnerabilities. Podman/Netavark may use its own firewall internally; this project does not install or rely on a separately maintained host nftables ruleset. A compromised gateway or VPN adapter is in the trust boundary.

## VPN-first operation from the host

The bundled experimental AmneziaWG adapter uses [synacker/amnezia-proxy](https://github.com/synacker/amnezia-proxy), pinned to a specific upstream commit in vpn/amnezia/Containerfile. It uses a userspace netstack, no TUN device or capabilities, SOCKS5 TCP only. It is a small third-party project, not the official Amnezia client and not independently audited. Review it before use; no claim of tested compatibility with your specific AWG config/server.

Export a full-tunnel IPv4 config (.vpn or wg-quick .conf) from AmneziaVPN and keep it outside the repository/build context, preferably mode 0600. A numeric public Endpoint avoids host-side DNS for the VPN handshake. Private keys are not in Git, command line or environment; the file is stored as a Podman secret and mounted only into the adapter, with owner 65532 and mode 0400. Host user/Podman secret storage remains trusted.

```bash
# config.sh:
EGRESS_MODE=vpn
VPN_PROVIDER=amnezia
VPN_CONFIG="$HOME/.config/safe-space/awg.conf"
VPN_IMAGE=localhost/safe-space-amnezia:local
```

On the host, after saving config.sh:

```bash
make build
make vpn-build
# Set password once before first startup:
make password
# First launch (or recreate) with EGRESS_MODE=vpn:
make up
make vpn-status
make check CHECK_MODE=vpn
make check-vpn
```

With the desktop running, control VPN from the Debian host (including via SSH), never from inside the desktop:

```bash
make vpn-off              # remove proxy and VPN; external internet unavailable
make check CHECK_MODE=offline
make vpn-on               # recreate VPN-only egress and verify HTTPS
make vpn-status           # report actual mode; probe HTTPS in VPN mode
make check CHECK_MODE=vpn
```

These targets do not recreate the desktop, alter its mounts, or restart the RDP relay. Active external connections can break. VPN-off deliberately means offline, not direct internet. Direct internet requires the separate explicit `make egress-direct` command. The switches are runtime-only: `make up` and `make egress` still use EGRESS_MODE in config.sh, so keep EGRESS_MODE=vpn (or offline) to prevent accidental direct startup. The status/enable probe validates topology and an HTTPS request, not the expected public exit IP; compare that separately against your VPN provider. An unsuccessful probe returns nonzero and never switches to direct mode. VPN startup via make up also probes HTTPS after starting RDP; a failed probe leaves the desktop available for diagnostics. Connectivity probes release the lifecycle lock so make vpn-off can run while a probe is outstanding; a replaced/stopped generation invalidates probe success. Network setup failures roll back partial egress containers. Shutdown attempts both components even if Podman cleanup fails, reports failure rather than claiming success, and does not require network preflight. Existing config.sh files retain their explicit mode.

For another VPN implementation set VPN_PROVIDER=custom, VPN_IMAGE to your locally built/reviewed image, and VPN_ARGS to its command args. Tokens @TRANSIT_IP@ and @CONFIG@ are replaced with the adapter transit address and mounted secret path (/etc/safe-space/vpn-config). Custom images must pre-create this empty regular file in a root-owned directory at build time (mode 0400, owner 65532:65532); the real secret is mounted only at runtime. The absolute target avoids runc failures when /run/secrets is read-only. Rebuild the bundled adapter with make vpn-build after updating. The image must run as UID/GID 65532 without capabilities/devices, provide unauthenticated SOCKS5 TCP CONNECT by numeric IPv4 at @TRANSIT_IP@:1080, and never dial forwarded traffic outside its tunnel. Its own endpoint connection is necessarily on the uplink. Other VPN clients requiring TUN or NET_ADMIN are not currently supported by this restricted adapter contract. Changing providers does not require desktop rebuild. No arbitrary Podman options or host sockets are exposed.

## Trusted peers

```bash
podman run -d --name safe-redis --network safe-space-rdp-internal --cap-drop NET_RAW --security-opt no-new-privileges docker.io/library/redis:7-alpine
# Desktop: redis-cli -h safe-redis ping
```

Peers are in the same trust zone. Do not dual-home arbitrary peers, publish peer services or give them privileged mode, NET_ADMIN or host sockets. Redis example is unauthenticated; protect sensitive data. Any dual-homed or malicious peer can undermine isolation by offering a relay.

## Development and storage

Edit packages/extra.txt and run `make build-desktop` then `make up`. The default list contains Go, gopls, Delve, GStreamer/CGO/WebRTC plugins, SIP tools, C/C++, Python, Node, Git, database clients and Firefox. Distribution versions, not pinned upstream SDKs.

| Host | Container | Access |
|---|---|---|
| data/home | /home/dev | RW |
| data/workspace | /workspace | RW |
| data/references | /references | RO |

```bash
# config.sh (custom data outside Git/build context)
DATA_DIR="$HOME/safe-space-data"
MOUNTS=(
  "$HOME/projects/backend|/mnt/backend|rw"
  "$HOME/projects/shared|/mnt/shared|ro"
)
```

up recreates the desktop (closing the old session); down removes only this project's runtime containers and relay, not networks, secrets or local storage. Do not mount your full home, credentials or sockets. Writable mounts can be changed/deleted, RO mounts can be read/exfiltrated.

## Tests

```bash
make check
LAN_TEST_URL=http://192.168.1.1 make check  # actual reachable LAN HTTP service
make status
make logs SERVICE=safe-space-egress
make logs SERVICE=safe-space-vpn
```

Check expects the configured EGRESS_MODE, or explicitly pass CHECK_MODE=direct, CHECK_MODE=vpn or CHECK_MODE=offline after switching. A missing/crashed proxy is a failure in online modes, not an offline success. It checks the configured RDP listener (TLS negotiation from an allowed local source, or explicit local rejection when only remote sources are allowed), direct egress, external DNS denial, proxy HTTP/CONNECT denial, peer DNS/HTTP, RDP peer isolation and an actual listening host HTTP service. The host canary binds a temporary listener to the host IPv4 selected for internet routing and closes it after testing. No user data is served. If a valid non-loopback host address cannot be determined, the check fails rather than claiming isolation. Test offline as well. For VPN, compare exit IP before/after, then run make check-vpn to interrupt the VPN and verify both DNS-name and literal-IP egress fail. The test restarts the adapter afterward. Also test actual LAN/VPN listeners, DNS and IPv6, internal network membership, persistence and RDP microphone in your environment.

From RDP terminal:
```bash
pactl list short sources
pactl list short sinks
gst-launch-1.0 -e pulsesrc ! audioconvert ! audioresample ! wavenc ! filesink location=/tmp/mic.wav
# Speak, Ctrl-C:
gst-launch-1.0 filesrc location=/tmp/mic.wav ! wavparse ! audioconvert ! pulsesink
```

This draft has passed earlier image-build, RDP negotiation and direct-mode smoke checks in CI, but a full graphical Remmina session, real VPN connectivity and complete runtime lifecycle still require local verification. Static CI alone is not evidence that RDP/audio or network behavior works. The previous draft used rootful Podman and host nftables; if you started it, stop those old rootful containers and verify/remove only its dedicated nftables table/network manually. Rootless does not manage old rootful resources. Existing local data must be backed up and checked for ownership. Never remove unrelated networks or host firewall tables.

### Rootless cleanup failures

The CI runner is pinned to Ubuntu 24.04 because Ubuntu 26.04 has a reported AppArmor/pasta signal-denial regression ([runner-images #15182](https://github.com/actions/runner-images/issues/15182)). Debian's related [bug #1100135](https://bugs.debian.org/cgi-bin/bugreport.cgi?bug=1100135) is marked fixed in apparmor 4.1.0~beta5-4. If cleanup fails locally, inspect the installed versions and kernel audit log:

```bash
podman version
apt-cache policy podman netavark aardvark-dns passt apparmor
sudo journalctl -k -b --no-pager | grep -Ei 'apparmor.*DENIED|pasta'
podman ps -a --filter name=safe-space
```

Do not disable AppArmor or reset Podman. Check installed security updates and the actual denial first. A cleanup error remains an error; the project attempts both egress components but cannot guarantee shutdown when the runtime itself refuses operations.

Runtime CI also uses a **reject-only SOCKS test fixture** to verify that unavailable VPN upstream traffic returns 502, VPN status fails, and host-side VPN-off preserves the desktop container. This is not a real VPN tunnel test and cannot demonstrate AmneziaWG compatibility or the expected exit IP.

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
