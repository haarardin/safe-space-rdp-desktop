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
VPN_SPLIT_CIDRS=()
DIRECT_SPLIT_CIDRS=()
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
make check
```

For daily use, `make vpn-off` disables external internet without restarting
RDP, `make vpn-on` applies the configured full or split VPN policy, and `make vpn-status` checks
connectivity. No direct internet test is required. Keep EGRESS_MODE=vpn (both lists empty for full VPN) for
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
| `make check` | Live smoke tests; use offline/direct for those modes |
| `make check-vpn` | Interrupt adapter and verify failure/recovery |
| `make status`, `make fingerprint`, `make shell` | Inspect runtime, TLS certificate or open shell |
| `make logs SERVICE=safe-space-vpn` | Follow selected container logs |
| `make down` | Stop runtime; preserve local data |

## Network modes

Use [list-driven VPN routing](#list-driven-vpn-routing) to choose between full VPN, VPN inclusion and direct exceptions. `vpn` in the diagram below means full VPN.

```text
direct:
  Remmina -> host allowlisted TCP relay -> podman exec -> XRDP
  desktop/peers [internal only] -> filtered HTTP CONNECT proxy -> uplink -> internet

vpn:
  desktop/peers [internal only] -> filtered HTTP CONNECT proxy
                                      |
                                [internal transit]
                                      |
                            VPN SOCKS5 adapter -> dedicated VPN uplink -> VPN server

split (either list populated):
  desktop/peers [internal only] -> filtered HTTP CONNECT proxy
                                  |-> direct uplink (direct-selected IPs)
                                  |-> transit -> VPN SOCKS5 (VPN-selected IPs)

offline:
  desktop/peers [internal only]; no egress proxy or VPN
```

The desktop always joins only safe-space-rdp-internal. No ports are published by containers. A dedicated transit network is internal and never joined by the desktop. In direct mode the proxy alone joins the direct uplink (`safe-space-rdp-uplink`, default 10.253.89.0/24). In full VPN mode the proxy has only the two internal networks and the VPN adapter joins its own `safe-space-rdp-vpn-uplink` (default 10.253.90.0/24). Either split policy adds the direct uplink to the proxy; the VPN adapter never shares that outbound bridge. The desktop remains internal-only. The separate uplinks reduce coupling when stopping the VPN adapter; both still depend on the host's rootless networking runtime. The gateway binds its listener only to its desktop-side IPv4 address. The VPN adapter must bind SOCKS5 to its transit address only. All bridges are created with isolate=true; the launcher validates driver, internal flag, IPv6 disabled, exact private /24, labels and overlap. Never silently reuse an old unrestricted bridge.

```bash
make egress-offline
make egress-direct
make egress-vpn
```

Switching replaces only the egress containers, not the desktop or RDP session. Existing external connections break when switching. The secure default is offline; select direct explicitly only when intended. The selected EGRESS_MODE in config.sh is used on the next `make up` (or `make egress`). Set it to vpn and clear both lists to retain full VPN startup; VPN-routed destinations never fall back to direct. No automatic container restart is configured.

The Go proxy implements HTTP forwarding and CONNECT for public IPv4 TCP. It denies special-use IPv4, private LAN, CGNAT, link-local and host route destinations; all IPv6 is denied. It resolves DNS over TCP using a public numeric resolver and rejects any mixed public/private A answer, then dials only the validated numeric IP. In full VPN mode both DNS and application connections use SOCKS5. In split mode both are classified by destination IPv4 under the chosen list; no fallback between dialers is implemented. No HTTP proxy environment is inherited by the egress containers. GUI Firefox and Chromium managed proxy policies, PAM environment and shell proxy variables are configured; NO_PROXY includes the internal subnet and configured peer aliases; explicitly bypass the proxy for native peer tools as needed. This is intentionally proxy-only egress: arbitrary UDP, QUIC, raw SIP/RTP/STUN/TURN UDP, ICMP and non-proxy-aware applications cannot reach the internet. Native TCP/UDP between trusted internal peers is still possible. A separate routed VPN mode for general IP/UDP traffic is not implemented.

The host routes are snapshotted for the destination denylist when egress starts. Re-run the same egress mode after routing changes, or go offline before changing routes. Wide VPN split-default routes can intentionally deny internet; choose an appropriate configuration. EXTRA_BLOCK_CIDRS can include router WAN addresses and other site-specific destinations. Proxy protection is not a guarantee against public relays, malicious trusted peers or kernel/runtime vulnerabilities. Podman/Netavark may use its own firewall internally; this project does not install or rely on a separately maintained host nftables ruleset. A compromised gateway or VPN adapter is in the trust boundary.

## VPN-first operation from the host

The bundled experimental Safe Space VPN adapter is implemented in this repository (`vpn/amnezia`) and uses the official [amneziawg-go/v3](https://github.com/amnezia-vpn/amneziawg-go) library, pinned in `go.mod` and `go.sum`. It uses the official userspace netstack, no TUN device or capabilities, and exposes only numeric IPv4 SOCKS5 TCP CONNECT on the transit address. The configuration parser, Endpoint resolution and SOCKS gateway are Safe Space code, not the official Amnezia CLI. This adapter has not been independently audited; compatibility with your actual AWG profile/server must be tested.

Export a full-tunnel IPv4 config (.vpn or wg-quick .conf) from AmneziaVPN and keep it outside the repository/build context, preferably mode 0600. A numeric IPv4 Endpoint avoids bootstrap DNS. Hostname Endpoints are resolved to IPv4 using the adapter's system DNS on its dedicated uplink before the tunnel starts (bounded timeout); client SOCKS requests never use that resolver. While the tunnel is running, the adapter checks peer handshake age and counters every minute. For a hostname with a missing or stale handshake (over 180 seconds) and no recent authenticated receive progress, it re-resolves the name and updates/rotates the numeric Endpoint when necessary. Before writing the new Endpoint it rechecks the peer in case a handshake, receive progress or authenticated roaming occurred during DNS lookup. The state check and UAPI write are not atomic; failed resolution retains the previous Endpoint. No client TCP traffic falls back to the uplink. IPv6-only Endpoints are not supported. The adapter does not execute wg-quick hooks or apply host routing settings. Blank optional export fields are treated as absent; unknown fields, unusable or self-referential keys, and an identical AllowedIPs prefix assigned to different peers fail early. Overlapping prefixes of different lengths remain valid (longest-prefix matching). `podman logs safe-space-vpn` reports peer index, last handshake age and byte counters without private keys or raw UAPI. Private keys are not in Git, command line or environment; the desktop build context is allowlisted to the Containerfile, package lists and three session scripts; local .config directories and VPN profiles are ignored by Git. Keep credentials outside the checkout anyway; ignore rules cannot protect already tracked files. The file is stored as a Podman secret and mounted only into the adapter, with owner 65532 and mode 0400. Host user/Podman secret storage remains trusted.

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
make check
make check-vpn
```

With the desktop running, control VPN from the Debian host (including via SSH), never from inside the desktop:

```bash
make vpn-off              # remove proxy and VPN; external internet unavailable
make check CHECK_MODE=offline
make vpn-on               # apply list-driven VPN; verify configured probes
make vpn-status           # report actual mode and connectivity check
make check
```

These targets do not recreate the desktop, alter its mounts, or restart the RDP relay. Active external connections can break. VPN-off deliberately means offline, not direct internet. All-direct internet requires the separate explicit `make egress-direct` command. The switches are runtime-only: `make up` and `make egress` still use EGRESS_MODE in config.sh, so keep EGRESS_MODE=vpn with both split lists empty (or offline) to prevent accidental direct startup. Full VPN status validates topology and HTTPS; split status validates topology and configured numeric route probes (verified TLS and an HTTP response for port 443, or a clearly labelled TCP-only probe on other ports without a TLS name), or reports that connectivity is unverified when probes are absent. Neither attests the public exit IP. An unsuccessful probe returns nonzero and never switches to direct mode. VPN startup via make up also probes connectivity as configured after starting RDP; a failed probe leaves the desktop available for diagnostics. Connectivity probes release the lifecycle lock so make vpn-off can run while a probe is outstanding; a replaced/stopped generation invalidates probe success. Network setup failures roll back partial egress containers. Shutdown attempts both components even if Podman cleanup fails, reports failure rather than claiming success, and does not require network preflight. Existing config.sh files retain their explicit mode.

For another VPN implementation set VPN_PROVIDER=custom, VPN_IMAGE to your locally built/reviewed image, and VPN_ARGS to its command args. Tokens @TRANSIT_IP@ and @CONFIG@ are replaced with the adapter transit address and mounted secret path (/etc/safe-space/vpn-config). Custom images must pre-create this empty regular file in a root-owned directory at build time (mode 0400, owner 65532:65532); the real secret is mounted only at runtime. The absolute target avoids runc failures when /run/secrets is read-only. Rebuild the bundled adapter with make vpn-build after updating. The image must run as UID/GID 65532 without capabilities/devices, provide unauthenticated SOCKS5 TCP CONNECT by numeric IPv4 at @TRANSIT_IP@:1080, and never dial forwarded traffic outside its tunnel. Its own endpoint connection is necessarily on the uplink. Other VPN clients requiring TUN or NET_ADMIN are not currently supported by this restricted adapter contract. Changing providers does not require desktop rebuild. No arbitrary Podman options or host sockets are exposed.

## Trusted peers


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

Peers are in the same trust zone. Do not dual-home arbitrary peers, publish peer services or give them privileged mode, NET_ADMIN or host sockets. Redis example is unauthenticated; protect sensitive data. Any dual-homed or malicious peer can undermine isolation by offering a relay.

## Development and storage

Edit packages/extra.txt and run `make build-desktop` then `make up`. The default list contains Go, gopls, Delve, Staticcheck, protobuf generators, GStreamer/CGO/WebRTC plugins, SIP tools, C/C++, Python, Node, Git, database clients, Firefox and Chromium, plus shell/development utilities, diagnostics, browser automation, document processing and OCR tools. Distribution versions, not pinned upstream SDKs. All additions come from the Debian 13 repositories. The expanded desktop image requires additional disk space and build time.

Some Debian command names differ from package names: `fd-find` supplies `fdfind`, and `bat` supplies `batcat`. The `yq` package is the jq-based YAML tool, not the standalone Go implementation. `p7zip-full` is a transitional package in Debian 13. Privileged diagnostics (including raw scans, packet capture, I/O monitoring and certain debugger operations) may be unavailable under the existing container restrictions. Installing tools does not grant capabilities or weaken isolation. Chromium is configured to use the filtered proxy with QUIC disabled; its sandbox must remain enabled. Browser startup depends on the rootless runtime's sandbox support; do not use `--no-sandbox` to make it work.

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

Check expects the effective configured EGRESS_MODE and split lists; explicitly pass CHECK_MODE=direct, CHECK_MODE=vpn (full), CHECK_MODE=split or CHECK_MODE=offline after switching. Split checks reject stale runtime lists. A missing/crashed proxy is a failure in online modes, not an offline success. It checks the configured RDP listener (TLS negotiation from an allowed local source, or explicit local rejection when only remote sources are allowed), direct egress, external DNS denial, proxy HTTP/CONNECT denial, internal peer IP/HTTP, RDP peer isolation and an actual listening host HTTP service. The host canary binds a temporary listener to the host IPv4 selected for internet routing and closes it after testing. No user data is served. If a valid non-loopback host address cannot be determined, the check fails rather than claiming isolation. Test offline as well. For full VPN, compare exit IP, then run make check-vpn to interrupt VPN and verify domain/numeric egress fail. In split mode configure both probes and verify VPN destinations fail while direct numeric destinations remain reachable. The test restarts the adapter afterward. Also test actual LAN/VPN listeners, DNS and IPv6, internal network membership, persistence and RDP microphone in your environment.

From RDP terminal:
```bash
pactl list short sources
pactl list short sinks
gst-launch-1.0 -e pulsesrc ! audioconvert ! audioresample ! wavenc ! filesink location=/tmp/mic.wav
# Speak, Ctrl-C:
gst-launch-1.0 filesrc location=/tmp/mic.wav ! wavparse ! audioconvert ! pulsesink
```

Earlier CI passed image builds and RDP negotiation; subsequent CI observed unexpected external DNS resolution on the internal network, prompting the DNS isolation migration above. On 2026-12-05 the maintainer reported all manual acceptance checks passing on Debian 13 / rootless Podman 5.4.2, including both split policies, RDP microphone/playback, persistence and lifecycle. This report applies to commit d4f773a, not later changes. Runtime CI on Ubuntu 24.04 / Podman 4.9.3 passed startup, DNS isolation, RDP, offline/persistence and VPN-only failure tests but observed direct connectivity failure after VPN stop in split mode. Separate outbound bridges are a mitigation; the cause and final CI result still require verification. Static CI alone is not evidence that RDP/audio or network behavior works. The previous draft used rootful Podman and host nftables; if you started it, stop those old rootful containers and verify/remove only its dedicated nftables table/network manually. Rootless does not manage old rootful resources. Existing local data must be backed up and checked for ownership. Never remove unrelated networks or host firewall tables.

### Rootless cleanup failures

The CI runner is pinned to Ubuntu 24.04 because Ubuntu 26.04 has a reported AppArmor/pasta signal-denial regression ([runner-images #15182](https://github.com/actions/runner-images/issues/15182)). Debian's related [bug #1100135](https://bugs.debian.org/cgi-bin/bugreport.cgi?bug=1100135) is marked fixed in apparmor 4.1.0~beta5-4. If cleanup fails locally, inspect the installed versions and kernel audit log:

```bash
podman version
apt-cache policy podman netavark aardvark-dns passt apparmor
sudo journalctl -k -b --no-pager | grep -Ei 'apparmor.*DENIED|pasta'
podman ps -a --filter name=safe-space
```

Do not disable AppArmor or reset Podman. Check installed security updates and the actual denial first. A cleanup error remains an error; the project attempts both egress components but cannot guarantee shutdown when the runtime itself refuses operations.

Go tests exercise config parsing, DNS, endpoint refresh, SOCKS rejection and a two-device local userspace AWG tunnel with a non-default parsed AWG profile, without real credentials or an external server. Runtime CI also starts the actual bundled adapter under its restricted container settings, resolves a local DNS alias, verifies a failed handshake produces HTTP 502 and checks startup rollback with an invalid profile. It uses a **reject-only SOCKS test fixture** to verify unavailable VPN upstream traffic returns 502, VPN status fails, direct split destinations survive adapter stop, full VPN removes the direct uplink, and host-side VPN-off preserves the desktop container. This is not a real VPN tunnel test and cannot demonstrate AmneziaWG compatibility or the expected exit IP.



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

## Proxy reliability and VPN MTU

For an IPv4 path where small HTTP requests work but TLS or larger transfers
stall, a lower tunnel MTU can help. The adapter respects the profile MTU
by default. Set an override in your existing `config.sh` (bundled adapter
only, 576..9000; not a universal optimal MTU):

```bash
VPN_MTU_OVERRIDE=1100
```

This does not change the original secret/profile, its obfuscation fields,
or the host interface. The effective MTU is reported in the VPN startup log.
Use `make build-egress vpn-build` after updating code, then `make vpn-on`
to apply the configuration without recreating the RDP desktop. Existing
external connections will be interrupted.

Supported tuning defaults (Go duration syntax):

```bash
PROXY_MAX_CONNECTIONS=256
PROXY_CONNECT_TIMEOUT=30s
PROXY_IDLE_TIMEOUT=10m
PROXY_TUNNEL_MAX_LIFETIME=24h
PROXY_MAX_IDLE_CONNECTIONS=64
PROXY_MAX_IDLE_CONNECTIONS_PER_HOST=8
PROXY_KEEPALIVE_TIMEOUT=60s
VPN_MAX_CONNECTIONS=384
VPN_CONNECT_TIMEOUT=20s
```

The connection limits apply to active requests/tunnels; the VPN has extra
capacity for TCP DNS. Set VPN_CONNECT_TIMEOUT below PROXY_CONNECT_TIMEOUT
to leave time for resolution and SOCKS negotiation. The idle timeout is
refreshed by relay progress in either direction and the lifetime is a hard
upper bound. Ordinary HTTP uses a bounded keep-alive pool keyed by both the
original authority and the vetted numeric destination; DNS and ACL/split
selection are evaluated on every request. CONNECT remains an opaque tunnel
(no TLS interception). Connection-oriented authentication is not pooled
when an Authorization header is present. No DNS TTL cache is introduced
because the standard resolver does not expose record TTLs. The existing
endpoint monitor still refreshes stale AWG endpoints; failed HTTPS checks
do not autonomously restart a healthy shared adapter or switch to direct.
Use `make vpn-status` to check and `make vpn-on` to retry a broken runtime.

Proxy and bundled VPN logs emit aggregate minute counters (active tunnels,
bytes, errors, rejected requests and timeouts), not visited URLs or
credentials. The existing fail-closed routing policy is unchanged.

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
Configure a reachable numeric IP:port in each route for acceptance
tests and `make check-vpn`. For port 443 the desktop now checks the
CONNECT tunnel, TLS certificate and HTTP response (without redirects or
local DNS). Defaults use `dns.google` for 8.8.8.8/8.8.4.4 and
`cloudflare-dns.com` for 1.1.1.1/1.0.0.1; other IPs must have a valid
IP certificate or an explicitly configured certificate name.
Set `VPN_SPLIT_TLS_NAME` and `DIRECT_SPLIT_TLS_NAME` for custom HTTPS
endpoints, including nonstandard TLS ports. Non-443 endpoints without a
TLS name are TCP-only; a successful TCP check is not HTTPS readiness.
Numeric probes cannot attest the exit IP or DNS resolution; `make check`
also tests a hostname through the proxy. Clear or change stale probe settings when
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
