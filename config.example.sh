# Copy to config.sh. This file is sourced as your normal host user.
# Only use trusted local configuration.
RDP_PORT=3389
CPUS=6
MEMORY=8g
SHM_SIZE=2g
# Relative paths are resolved relative to this repository.
DATA_DIR=./data
# Additional IPv4 ranges to block, e.g. a router's WAN IP (hairpin NAT).
EXTRA_BLOCK_CIDRS=()
# Format: source|container target|ro or rw
# Targets must be children of /mnt. Default workspace and references are separate.
MOUNTS=(
    # "$HOME/projects/my-service|/mnt/my-service|rw"
    # "$HOME/projects/shared-lib|/mnt/shared-lib|ro"
)
