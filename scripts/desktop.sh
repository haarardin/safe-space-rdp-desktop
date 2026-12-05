#!/usr/bin/env bash
# Sourced by the Makefile; not a standalone launcher.
storage() {
    mkdir -p "$DATA_DIR"
    local dir
    for dir in home workspace references; do
        [[ ! -L "$DATA_DIR/$dir" ]] || die "Refusing symlinked data directory: $DATA_DIR/$dir"
        mkdir -p "$DATA_DIR/$dir"
        [[ -O "$DATA_DIR/$dir" && -d "$DATA_DIR/$dir" ]] || die "Data directory must be owned by you: $DATA_DIR/$dir"
    done
    chmod 0700 "$DATA_DIR/home"
}
password() {
    ! running "$NAME" || die "Run make down before changing the RDP password."
    local first second hash
    read -rsp 'RDP password (at least 12 characters): ' first; echo
    read -rsp 'Repeat password: ' second; echo
    [[ ${#first} -ge 12 && "$first" == "$second" ]] || die "Passwords differ or too short"
    hash=$(printf '%s\n' "$first" | openssl passwd -6 -stdin)
    unset first second
    create_secret "$SECRET" - <<<"$hash" >/dev/null
}
stop_relay() { systemctl --user stop "$RELAY" 2>/dev/null || true; }
validate_rdp() {
    python3 scripts/rdp-relay.py --bind "$RDP_BIND_ADDRESS" --port "$RDP_PORT" \
        --allow "${RDP_ALLOWED_CIDRS[@]}" --validate
}
relay() {
    validate_rdp || return 1
    stop_relay
    systemd-run --user --unit="$RELAY" --collect \
        --property=Restart=on-failure --property=Type=notify \
        --property=NotifyAccess=main --property=TimeoutStartSec=10s \
        "$(command -v python3)" "$PWD/scripts/rdp-relay.py" \
        --bind "$RDP_BIND_ADDRESS" --port "$RDP_PORT" \
        --podman "$(type -P podman)" --allow "${RDP_ALLOWED_CIDRS[@]}" 9>&- || return 1
    systemctl --user is-active --quiet "$RELAY"
}
desktop_prepare() {
    network
    storage
    podman image exists "$IMAGE" || die "Run make build first"
    podman secret inspect "$SECRET" >/dev/null || die "Run make password first"
    mounts=(-v "$DATA_DIR/home:/home/dev:rw" -v "$DATA_DIR/workspace:/workspace:rw" -v "$DATA_DIR/references:/references:ro")
    local spec src dst mode rest
    for spec in "${MOUNTS[@]}"; do
        IFS='|' read -r src dst mode rest <<<"$spec"
        [[ -n "$src" && -z "$rest" && "$dst" =~ ^/mnt/[a-zA-Z0-9_][a-zA-Z0-9_.-]*$ && ( "$mode" == ro || "$mode" == rw ) ]] || die "Invalid mount: $spec"
        src=$(realpath -e -- "$src")
        [[ "$src" != / && "$src" != *:* && "$src" != /run && "$src" != /run/* && "$src" != /proc && "$src" != /proc/* && "$src" != /sys && "$src" != /sys/* && "$src" != /dev && "$src" != /dev/* ]] || die "Unsafe mount: $src"
        mounts+=(-v "$src:$dst:$mode")
    done
    peer_hosts=$(python3 scripts/peer-hosts.py "$INTERNAL_SUBNET" "${PEER_HOSTS[@]}")
    validate_mode "$EGRESS_MODE"
    validate_rdp
    stop_relay
    remove "$NAME"
}
desktop_start() {
    local proxy="http://$PROXY_IP:3128"
    local no_proxy="localhost,127.0.0.1,::1,$INTERNAL_SUBNET,postgres,redis,safe-redis" spec
    for spec in "${PEER_HOSTS[@]}"; do no_proxy+=",${spec%%=*},${spec#*=}"; done
    local proxy_env=(-e "http_proxy=$proxy" -e "https_proxy=$proxy" -e "HTTP_PROXY=$proxy" -e "HTTPS_PROXY=$proxy"
                     -e "no_proxy=$no_proxy" -e "NO_PROXY=$no_proxy" -e "SAFE_PROXY_IP=$PROXY_IP")
    podman run -d --name "$NAME" --hostname workstation --init \
        --userns=keep-id:uid=1000,gid=1000 --user 0:0 \
        --network "$NETWORK" --no-hosts --dns 127.0.0.1 --http-proxy=false \
        --cpus "$CPUS" --memory "$MEMORY" --shm-size "$SHM_SIZE" \
        --pids-limit 4096 --cap-drop NET_RAW --cap-drop MKNOD --cap-drop NET_ADMIN --cap-drop SYS_ADMIN --cap-drop SYS_PTRACE \
        --security-opt no-new-privileges --secret "$SECRET,target=rdp-password-hash,mode=0400" \
        "${proxy_env[@]}" -e "SAFE_PEER_HOSTS=$peer_hosts" "${mounts[@]}" "$IMAGE" >/dev/null
    if ! validate_attachment "$NAME" "$NETWORK" || ! no_default "$NAME"; then
        remove "$NAME"; die "Unsafe desktop network"
    fi
    if ! python3 scripts/dns-isolation.py "$NAME" "$NETWORK"; then
        remove "$NAME"; die "Unsafe desktop DNS"
    fi
    if ! wait_tcp "$NAME" 3389; then
        podman logs "$NAME" >&2 || true
        remove "$NAME"; die "XRDP did not become ready"
    fi
}
