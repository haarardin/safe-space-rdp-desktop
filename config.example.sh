# Trusted local shell configuration.
RDP_PORT=3389
CPUS=6
MEMORY=8g
SHM_SIZE=2g
DATA_DIR=./data
# Use distinct unused private /24 networks.
INTERNAL_SUBNET=10.253.87.0/24
TRANSIT_SUBNET=10.253.88.0/24
UPLINK_SUBNET=10.253.89.0/24
# direct | vpn | offline
EGRESS_MODE=direct
DNS_IP=1.1.1.1
EXTRA_BLOCK_CIDRS=()
# amnezia (experimental bundled adapter) or custom
VPN_PROVIDER=amnezia
VPN_CONFIG=./vpn.conf
VPN_IMAGE=localhost/safe-space-amnezia:local
# Custom provider must listen on transit IP:1080, support unauthenticated
# SOCKS5 TCP CONNECT by numeric IPv4, and NEVER dial application traffic
# outside its tunnel. It runs unprivileged with no devices/capabilities.
# Tokens @TRANSIT_IP@ and @CONFIG@ are replaced in these arguments.
VPN_ARGS=()
MOUNTS=(
    # "$HOME/projects/my-service|/mnt/my-service|rw"
    # "$HOME/projects/shared-lib|/mnt/shared-lib|ro"
)
