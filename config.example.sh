# Trusted local shell configuration.
RDP_BIND_ADDRESS=127.0.0.1
RDP_PORT=3389
# IPv4 source CIDRs (OR semantics); no implicit localhost exception.
RDP_ALLOWED_CIDRS=(
    "127.0.0.1/32"
    # "192.168.88.0/24"
    # "192.168.89.0/24"
    # "10.10.0.50/32"
)
# For LAN access set RDP_BIND_ADDRESS to the host's LAN IP and add the
# corresponding client CIDRs. Use 0.0.0.0 only to listen on all IPv4 interfaces.
CPUS=6
MEMORY=8g
SHM_SIZE=2g
DATA_DIR=./data
# Use distinct unused private /24 networks.
INTERNAL_SUBNET=10.253.87.0/24
TRANSIT_SUBNET=10.253.88.0/24
UPLINK_SUBNET=10.253.89.0/24
# direct | vpn | split | offline; for VPN-only startup set vpn (or offline).
# Host controls: make vpn-on, make vpn-off, make vpn-status.
EGRESS_MODE=offline
DNS_IP=1.1.1.1
EXTRA_BLOCK_CIDRS=()
# Used only in split mode. Canonical public IPv4 CIDRs; /32 for single IP.
VPN_SPLIT_CIDRS=(
    # "8.8.8.8/32"
    # "8.8.4.0/24"
)
# Required in split mode: reachable numeric IP:port inside/outside the list.
VPN_SPLIT_PROBE=""
DIRECT_SPLIT_PROBE=""
# amnezia (experimental bundled adapter) or custom
VPN_PROVIDER=amnezia
VPN_CONFIG=./vpn.conf
VPN_IMAGE=localhost/safe-space-amnezia:local
# Custom provider must listen on transit IP:1080, support unauthenticated
# SOCKS5 TCP CONNECT by numeric IPv4, and NEVER dial application traffic
# outside its tunnel. It runs unprivileged with no devices/capabilities.
# Tokens @TRANSIT_IP@ and @CONFIG@ are replaced in these arguments.
# Custom images must pre-create an empty /etc/safe-space/vpn-config file
# (owner 65532:65532, mode 0400); Podman mounts the real secret at runtime.
VPN_ARGS=()
MOUNTS=(
    # "$HOME/projects/my-service|/mnt/my-service|rw"
    # "$HOME/projects/shared-lib|/mnt/shared-lib|ro"
)
