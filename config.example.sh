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
UPLINK_SUBNET=10.253.89.0/24       # direct proxy only
VPN_UPLINK_SUBNET=10.253.90.0/24   # VPN adapter only
# direct | vpn | offline; legacy split is an alias for vpn.
# VPN automatically selects routing from the two lists below.
# Host controls: make vpn-on, make vpn-off, make vpn-status.
EGRESS_MODE=offline
DNS_IP=1.1.1.1
EXTRA_BLOCK_CIDRS=()
# VPN routing: fill ONLY ONE list (canonical IPv4 CIDRs, /32 for single IP).
# VPN_SPLIT_CIDRS: only these go via VPN; other permitted IPs go direct.
VPN_SPLIT_CIDRS=(
    # "8.8.8.8/32"
    # "8.8.4.0/24"
)
# DIRECT_SPLIT_CIDRS: only these go direct; all other permitted IPs use VPN.
DIRECT_SPLIT_CIDRS=(
    # "1.1.1.1/32"
)
# Both lists empty = full VPN. Both nonempty = configuration error.
# Optional pair for connectivity checks, required for split check-vpn.
# VPN probe must use VPN; direct probe must use direct under selected policy.
VPN_SPLIT_PROBE=""
DIRECT_SPLIT_PROBE=""
# For TLS on port 443, use the IP certificate or the known DNS endpoint name.
# Set a certificate hostname for custom endpoints (also enables TLS on other ports).
VPN_SPLIT_TLS_NAME=""
DIRECT_SPLIT_TLS_NAME=""
# Bounded proxy tuning; these defaults are suitable for a small workstation.
PROXY_MAX_CONNECTIONS=256
PROXY_CONNECT_TIMEOUT=30s
PROXY_IDLE_TIMEOUT=10m
PROXY_TUNNEL_MAX_LIFETIME=24h
PROXY_MAX_IDLE_CONNECTIONS=64
PROXY_MAX_IDLE_CONNECTIONS_PER_HOST=8
PROXY_KEEPALIVE_TIMEOUT=60s
VPN_MAX_CONNECTIONS=384
VPN_CONNECT_TIMEOUT=20s
# amnezia (bundled official-Go-library userspace adapter) or custom
VPN_PROVIDER=amnezia
VPN_CONFIG=./vpn.conf
# Empty retains the profile MTU. For problematic IPv4 paths try 1100.
# Bundled Amnezia adapter only; no modification of the original profile.
VPN_MTU_OVERRIDE=""
VPN_IMAGE=localhost/safe-space-amnezia:local
# Custom provider must listen on transit IP:1080, support unauthenticated
# SOCKS5 TCP CONNECT by numeric IPv4, and NEVER dial application traffic
# outside its tunnel. It runs unprivileged with no devices/capabilities.
# Tokens @TRANSIT_IP@ and @CONFIG@ are replaced in these arguments.
# Custom images must pre-create an empty /etc/safe-space/vpn-config file
# (owner 65532:65532, mode 0400); Podman mounts the real secret at runtime.
VPN_ARGS=()
# Trusted static peer aliases (use a fixed IP on the internal network).
PEER_HOSTS=(
    # "redis=10.253.87.20"
)
MOUNTS=(
    # "$HOME/projects/my-service|/mnt/my-service|rw"
    # "$HOME/projects/shared-lib|/mnt/shared-lib|ro"
)
