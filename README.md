# Safe Space RDP Desktop

A Debian 13 XFCE development workstation in Podman, with native XRDP (Remmina), persistent data and a dedicated internet-capable network restricted by host nftables. This is a first implementation, not a VM or a certified sandbox.

## Quick start (Debian 13 host)

Install host requirements:

```bash
sudo apt update
sudo apt install podman netavark aardvark-dns nftables iproute2 python3 openssl curl netcat-openbsd remmina remmina-plugin-rdp
git clone https://github.com/haarardin/safe-space-rdp-desktop.git
cd safe-space-rdp-desktop
cp config.example.sh config.sh
./safe-space build
./safe-space password
./safe-space up
./safe-space fingerprint
```

Use a regular host account (not root). The launcher uses sudo for **rootful Podman** and a dedicated host nftables table. This is intentional: rootless user-mode network egress is not protected by an ordinary host FORWARD filter. The desktop login is the unprivileged user `dev`, mapped to the host user's numeric UID/GID. XRDP and PAM require root service processes inside the container. No privileged mode, NET_ADMIN, host networking, host Podman socket, or automatic host home mount.

### Remmina

* Protocol: RDP; server: `127.0.0.1:3389` (configurable); username: `dev`; password: the password you entered.
* Use the Xorg session and dynamic resolution. Under Advanced, sound: local, microphone redirection: `sys:pulse` (option names vary by Remmina version).
* Verify the self-signed TLS fingerprint using `./safe-space fingerprint` before accepting it. It changes on container startup. Do not permanently disable certificate verification.
* For another machine, use an SSH tunnel to the host's loopback RDP port, rather than exposing port 3389. Clipboard is enabled; disable it in Remmina if not wanted. Drive redirection is disabled server-side.

### Audio acceptance test

In an RDP desktop terminal, run:

```bash
pactl list short sources
pactl list short sinks
wpctl status
gst-launch-1.0 -e pulsesrc ! audioconvert ! audioresample ! wavenc ! filesink location=/tmp/mic.wav
# Speak, then Ctrl-C
gst-launch-1.0 filesrc location=/tmp/mic.wav ! wavparse ! audioconvert ! pulsesink
```

The expected devices include xrdp-source and xrdp-sink. Debian's pipewire-module-xrdp installs a desktop autostart script; the session starts PipeWire, Pulse compatibility and WirePlumber without systemd. The microphone and playback must be verified with Remmina, not merely by checking TCP 3389.

## Packages and persistence

Edit `packages/extra.txt` (one Debian package per line), then:

```bash
./safe-space build
./safe-space up
```

This explicitly recreates the container and closes the old desktop session. Packages are image state; the local data directory is not deleted. The default list includes Go, GStreamer and its CGO development headers, WebRTC/RTP plugins, FFmpeg, SIP tools, C/C++, PostgreSQL/Redis clients, Python, Node and Git. Debian package versions are used, not pinned upstream SDK versions.

| Local directory | Container path | Access |
|---|---|---|
| data/home | /home/dev | read/write, persistent settings and credentials |
| data/workspace | /workspace | read/write, persistent projects |
| data/references | /references | read-only |
| optional config.sh MOUNTS | /mnt/name | explicit ro or rw |

Set DATA_DIR to an absolute path outside the repository on a separate disk if desired. Keep custom data directories outside the build context and Git. Back up these directories outside the project. Additional mounts use `source|/mnt/name|ro` or `rw`, e.g.:

```bash
MOUNTS=(
  "$HOME/projects/backend|/mnt/backend|rw"
  "$HOME/projects/shared|/mnt/shared|ro"
)
```

Never mount your entire home, credential directories or container sockets unless you deliberately want to expose them. Writable mounts can be changed or deleted by desktop applications. Read-only mounts can still be read and exfiltrated over the internet. XRDP service root is not remapped to a subordinate host UID in v1.

## Network policy

Fixed named rootful bridge `safe-space-rdp`, interface `ssrdp0`, IPv4 subnet `10.253.87.0/24`, gateway `10.253.87.1`. The bridge name/subnet are reserved for this project. The launcher checks for route overlap and validates an existing network before using it. It installs the scoped `inet safe_space_rdp` nftables table before build RUN networking or starting the desktop; it does not flush the host's other tables.

* Public IPv4 internet is allowed through the host's existing routing and NAT. The physical router is a next hop, not an accessible service.
* RFC1918, CGNAT, link-local/metadata, loopback and other reserved destination ranges are denied for routed egress. Host services are blocked except the bridge DNS service and replies to host-initiated connections (such as Remmina).
* Existing explicit non-default IPv4 routes in all host routing tables and route next-hop addresses are added to the deny set, including public-address LAN/VPN routes. Broad split-default VPN routes can therefore block public internet intentionally; do not remove deny ranges blindly.
* IPv6 forwarding and IPv6 access to the host are blocked. No external inbound forwarded connections except established/related replies. Peers on the same bridge can communicate directly; they are trusted members, not isolated from each other.
* Aardvark DNS forwards non-peer names to 1.1.1.1 and 9.9.9.9, rather than the host's LAN resolver.
* Base image pulls are host-side trusted operations; build RUN steps use the guarded bridge. No inherited HTTP proxy environment from Podman.

Attach a trusted companion container to the same **rootful** network, for example:

```bash
sudo podman run -d --name safe-redis --network safe-space-rdp --cap-drop NET_RAW --security-opt no-new-privileges docker.io/library/redis:7-alpine
# Inside the desktop:
redis-cli -h safe-redis ping
```

Do not publish peer ports or connect peers to other networks unless you intend to create another access path. A peer can proxy traffic if allowed to reach another network. Do not give peer containers NET_ADMIN, NET_RAW, privileged mode, or host sockets. The example uses an unauthenticated Redis server accessible to all peers; use credentials for sensitive data.

### Important security limits and operations

This is **host firewall dependent**. No auto-start or restart policy is configured: start using the launcher, never raw podman start. After host routing/VPN changes run `./safe-space firewall` to refresh the route deny list; stop the desktop and peers before changing routes if strong isolation is required. If a firewall manager flushes the table, protection is lost while containers run. Do not flush nftables; stop the entire protected network before any firewall reload that might remove its rules. Verify firewall presence with `./safe-space status`. A separate managed systemd firewall lifecycle/monitor is a future task. The static private ranges remain blocked while the table exists, even after route changes.

Add router WAN/public IPs or other site-specific destinations to EXTRA_BLOCK_CIDRS in config.sh to block public-IP hairpin NAT. Public proxies, VPN tunnels and internet services can relay to otherwise blocked destinations; this is IP-level isolation, not application-layer content control. Host administrators and explicitly mounted files are trusted. Containers share the host kernel; use a VM for hostile code.

## Commands and validation

```bash
./safe-space status
./safe-space check
./safe-space shell
./safe-space logs
./safe-space down
```

Down removes only the workstation container, not data, network, firewall, password or peers. Password is entered interactively and stored as a SHA-512 crypt hash in a Podman secret (root-owned Podman storage); to change it, down, password, up. The repository does not contain passwords.

Static checks: `for f in safe-space config.example.sh container/*.sh tests/smoke.sh; do bash -n "$f" || exit; done` and `python3 -m unittest discover -s tests`. The smoke test checks local RDP TCP, public HTTPS, development tools, peer name resolution/HTTP and denial of a live host listener. It requires the default development package list and a free host port 18081. For a real reachable LAN HTTP(S) service, run `LAN_TEST_URL=http://192.168.1.1 ./safe-space check` with your actual router address. The test requires the URL to respond successfully from the host and fail from the container. Before daily use, also verify no IPv6 route, record and play audio, disconnect/reconnect, and rebuild with a marker in /home/dev and /workspace.

This version has not yet been runtime-tested in a real Debian/Podman/Remmina environment. In particular XRDP/PAM/Xorg permissions, PipeWire source/sink creation, Netavark firewall interaction and persistent session reconnection need validation before security-sensitive use.
