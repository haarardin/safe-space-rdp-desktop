#!/usr/bin/env bash
# Sourced by the Makefile; not a standalone launcher.
# Resolve list-driven VPN before changing runtime state.
effective_egress_mode() {
    local requested=$1
    validate_mode "$requested"
    case "$requested" in
        direct|offline) printf '%s\n' "$requested"; return ;;
    esac
    if (( ${#VPN_SPLIT_CIDRS[@]} && ${#DIRECT_SPLIT_CIDRS[@]} )); then
        die "Fill only one of VPN_SPLIT_CIDRS or DIRECT_SPLIT_CIDRS"
    fi
    if (( ${#VPN_SPLIT_CIDRS[@]} || ${#DIRECT_SPLIT_CIDRS[@]} )); then
        python3 scripts/split-config.py "${VPN_SPLIT_CIDRS[*]}" "${DIRECT_SPLIT_CIDRS[*]}" "${VPN_SPLIT_PROBE:-}" "${DIRECT_SPLIT_PROBE:-}" "${VPN_SPLIT_TLS_NAME:-}" "${DIRECT_SPLIT_TLS_NAME:-}" || return 1
        printf '%s\n' split
    else
        printf '%s\n' vpn
    fi
}

# The bundled adapter can be running while resolving its Endpoint.
# Check the actual SOCKS listener from the transit-connected proxy.
wait_bundled_vpn() {
    local i
    for ((i=0;i<35;i++)); do
        running "$VPN" || break
        running "$PROXY" || break
        if podman exec "$PROXY" nc -z -w 1 "$VPN_IP" 1080 >/dev/null 2>&1; then
            return 0
        fi
        sleep 1
    done
    podman logs --tail 50 "$VPN" >&2 || true
    return 1
}

# Stop traffic before attempting removal. A cleanup error must not prevent
# attempting to stop the other egress component.
egress_shutdown() {
    local failed=0
    (quiesce_remove "$PROXY") || failed=1
    (quiesce_remove "$VPN") || failed=1
    return "$failed"
}

egress() (
    local mode=$1 blocked
    validate_mode "$mode"
    if [[ $mode == vpn || $mode == split ]]; then
        if [[ -n ${VPN_MTU_OVERRIDE:-} ]]; then
            [[ "$VPN_PROVIDER" == amnezia ]] || die "VPN_MTU_OVERRIDE is only supported by the bundled adapter"
            [[ "$VPN_MTU_OVERRIDE" =~ ^[1-9][0-9]{2,3}$ ]] &&
                (( VPN_MTU_OVERRIDE >= 576 && VPN_MTU_OVERRIDE <= 9000 )) || die "Invalid VPN_MTU_OVERRIDE (576..9000)"
        fi
    fi
    # Remove old route first. A failed switch never restores direct egress.
    egress_shutdown || die "Egress cleanup failed; inspect container state before proceeding"
    [[ $mode != offline ]] || { echo "Offline: no egress gateway"; return; }
    # Roll back partially created containers on failure or interruption.
    trap 'rc=$?; trap - EXIT; if (( rc != 0 )); then egress_shutdown || echo "WARNING: rollback incomplete" >&2; fi; exit "$rc"' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    network
    if running "$NAME"; then
        validate_attachment "$NAME" "$NETWORK" || die "Desktop network differs; run make up"
        no_default "$NAME" || die "Unsafe desktop default route"
        local actual
        actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$NAME")
        grep -Fxq "SAFE_PROXY_IP=$PROXY_IP" <<<"$actual" || die "Desktop proxy IP changed; run make up"
    fi
    podman image exists "$PROXY_IMAGE" || die "Run make build first"
    if [[ $mode == direct || $mode == split ]]; then
        python3 scripts/networks.py ensure "$UPLINK" "$UPLINK_SUBNET" outbound
    fi
    blocked=$(python3 scripts/networks.py blocks "${EXTRA_BLOCK_CIDRS[@]}")
    local opts=(--network "$NETWORK:ip=$PROXY_IP")
    local vars=(-e "MODE=$mode" -e "LISTEN=$PROXY_IP:3128" -e "CLIENT_SUBNET=$INTERNAL_SUBNET"
                -e "BLOCK_CIDRS=$blocked" -e "DNS_IP=$DNS_IP"
                -e "PROXY_MAX_CONNECTIONS=$PROXY_MAX_CONNECTIONS" -e "PROXY_CONNECT_TIMEOUT=$PROXY_CONNECT_TIMEOUT"
                -e "PROXY_IDLE_TIMEOUT=$PROXY_IDLE_TIMEOUT" -e "PROXY_TUNNEL_MAX_LIFETIME=$PROXY_TUNNEL_MAX_LIFETIME"
                -e "PROXY_MAX_IDLE_CONNECTIONS=$PROXY_MAX_IDLE_CONNECTIONS" -e "PROXY_MAX_IDLE_CONNECTIONS_PER_HOST=$PROXY_MAX_IDLE_CONNECTIONS_PER_HOST"
                -e "PROXY_KEEPALIVE_TIMEOUT=$PROXY_KEEPALIVE_TIMEOUT" -e "VPN_CONNECT_TIMEOUT=$VPN_CONNECT_TIMEOUT")
    if [[ $mode == vpn || $mode == split ]]; then
        python3 scripts/networks.py ensure "$TRANSIT" "$TRANSIT_SUBNET" internal
        # Never share the direct proxy uplink with the VPN adapter.
        python3 scripts/networks.py ensure "$VPN_UPLINK" "$VPN_UPLINK_SUBNET" outbound
        [[ -s "$VPN_CONFIG" ]] || die "Missing VPN_CONFIG"
        podman image exists "$VPN_IMAGE" || die "Build provider: make vpn-build"
        local args=() arg
        case "$VPN_PROVIDER" in
            amnezia) args=(-config /etc/safe-space/vpn-config -socks-listen "$VPN_IP:1080" -http-listen "" -mtu "$VPN_MTU_OVERRIDE") ;;
            custom)
                for arg in "${VPN_ARGS[@]}"; do
                    arg=${arg//@TRANSIT_IP@/$VPN_IP}
                    args+=("${arg//@CONFIG@/\/etc\/safe-space\/vpn-config}")
                done
                ;;
            *) die "Unknown VPN_PROVIDER" ;;
        esac
        create_secret "$VPN_SECRET" "$VPN_CONFIG" >/dev/null
        podman run -d --name "$VPN" --network "$TRANSIT:ip=$VPN_IP" --network "$VPN_UPLINK" \
            --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges \
            --sysctl net.ipv4.ip_forward=0 --sysctl net.ipv6.conf.all.forwarding=0 \
            --read-only --http-proxy=false --no-hosts \
            -e "VPN_MAX_CONNECTIONS=$VPN_MAX_CONNECTIONS" -e "VPN_CONNECT_TIMEOUT=$VPN_CONNECT_TIMEOUT" \
            -e "PROXY_IDLE_TIMEOUT=$PROXY_IDLE_TIMEOUT" -e "PROXY_TUNNEL_MAX_LIFETIME=$PROXY_TUNNEL_MAX_LIFETIME" \
            --secret "$VPN_SECRET,target=/etc/safe-space/vpn-config,uid=65532,gid=65532,mode=0400" \
            "$VPN_IMAGE" "${args[@]}" >/dev/null
        if ! validate_attachment "$VPN" "$TRANSIT" "$VPN_UPLINK" || ! running "$VPN"; then
            if [[ $VPN_PROVIDER == amnezia ]]; then podman logs --tail 50 "$VPN" >&2 || true; fi
            die "Bad VPN adapter topology or startup"
        fi
        opts+=(--network "$TRANSIT")
        vars+=(-e "SOCKS_UPSTREAM=$VPN_IP:1080" -e "TRANSIT_SUBNET=$TRANSIT_SUBNET")
        if [[ $mode == split ]]; then
            opts+=(--network "$UPLINK")
            vars+=(-e "VPN_SPLIT_CIDRS=${VPN_SPLIT_CIDRS[*]}" -e "DIRECT_SPLIT_CIDRS=${DIRECT_SPLIT_CIDRS[*]}" -e "VPN_SPLIT_PROBE=$VPN_SPLIT_PROBE" -e "DIRECT_SPLIT_PROBE=$DIRECT_SPLIT_PROBE" -e "VPN_SPLIT_TLS_NAME=$VPN_SPLIT_TLS_NAME" -e "DIRECT_SPLIT_TLS_NAME=$DIRECT_SPLIT_TLS_NAME")
        fi
    else
        opts+=(--network "$UPLINK")
    fi
    if ! podman run -d --name "$PROXY" "${opts[@]}" "${vars[@]}" \
        --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges \
        --sysctl net.ipv4.ip_forward=0 --sysctl net.ipv6.conf.all.forwarding=0 \
        --read-only --http-proxy=false --no-hosts --dns 127.0.0.1 "$PROXY_IMAGE" >/dev/null; then
        die "Proxy startup failed; rolling back"
    fi
    if [[ $mode == vpn ]]; then
        if ! validate_attachment "$PROXY" "$NETWORK" "$TRANSIT" || ! no_default "$PROXY"; then die "Bad VPN proxy topology"; fi
    elif [[ $mode == split ]]; then
        validate_attachment "$PROXY" "$NETWORK" "$TRANSIT" "$UPLINK" || die "Bad split proxy topology"
        python3 scripts/split-topology.py "$PROXY" "$UPLINK" "${DIRECT_SPLIT_PROBE:-1.1.1.1:443}"
    else
        if ! validate_attachment "$PROXY" "$NETWORK" "$UPLINK"; then die "Bad direct proxy topology"; fi
    fi
    # The proxy binds to the internal address, not loopback.
    local ready=false
    for ((i=0;i<30;i++)); do
        if ! running "$PROXY"; then break; fi
        if podman exec "$PROXY" nc -z -w 1 "$PROXY_IP" 3128 >/dev/null 2>&1; then ready=true; break; fi
        sleep .2
    done
    if [[ $ready != true ]]; then
        podman logs "$PROXY" >&2 || true
        die "Egress proxy failed to listen"
    fi
    if [[ $mode == vpn || $mode == split ]] && [[ $VPN_PROVIDER == amnezia ]]; then
        wait_bundled_vpn || die "VPN SOCKS listener failed to start (see adapter logs above)"
    fi
    echo "Egress mode: $mode"
    trap - EXIT INT TERM
)

vpn_generation() {
    local name state
    for name in "$NAME" "$PROXY" "$VPN"; do
        state=$(podman inspect -f '{{.Id}} {{.State.Running}} {{.State.StartedAt}}' "$name") || return 1
        [[ "$state" == *" true "* ]] || return 1
        printf '%s\n' "$state"
    done
}

# A listening proxy alone does not establish that the VPN tunnel works.
vpn_probe() {
    local actual before after i expected=${1:-} snapshot=${2:-}
    before=$(vpn_generation) || die "VPN components are not available"
    [[ -z "$snapshot" || "$snapshot" == "$before" ]] || die "VPN generation changed before probe"
    running "$NAME" || die "Desktop is not running"
    running "$PROXY" || die "VPN proxy is not running"
    running "$VPN" || die "VPN adapter is not running"
    validate_attachment "$NAME" "$NETWORK" || die "Unsafe desktop topology"
    no_default "$NAME" || die "Unexpected desktop default route"
    actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$PROXY")
    if [[ -n "$expected" ]]; then
        grep -Fxq "MODE=$expected" <<<"$actual" || die "Requested VPN mode changed before probe"
    fi
    if grep -Fxq 'MODE=split' <<<"$actual"; then
        if grep -Eq '^DIRECT_SPLIT_CIDRS=.+$' <<<"$actual"; then echo "Split policy: direct exceptions (default VPN)"; else echo "Split policy: VPN inclusion (default direct)"; fi
        validate_attachment "$PROXY" "$NETWORK" "$TRANSIT" "$UPLINK" || die "Bad split proxy topology"
        validate_attachment "$VPN" "$TRANSIT" "$VPN_UPLINK" || die "Unexpected VPN topology"
        local protected direct protected_tls direct_tls
        protected=$(sed -n 's/^VPN_SPLIT_PROBE=//p' <<<"$actual")
        direct=$(sed -n 's/^DIRECT_SPLIT_PROBE=//p' <<<"$actual")
        protected_tls=$(sed -n 's/^VPN_SPLIT_TLS_NAME=//p' <<<"$actual")
        direct_tls=$(sed -n 's/^DIRECT_SPLIT_TLS_NAME=//p' <<<"$actual")
        python3 scripts/split-topology.py "$PROXY" "$UPLINK" "${direct:-1.1.1.1:443}"
        if [[ -z "$protected" && -z "$direct" ]]; then
            after=$(vpn_generation) || die "VPN stopped during probe"
            [[ "$before" == "$after" ]] || die "VPN changed during probe"
            echo "Split topology validated; TCP connectivity not verified (configure both split probes)"
            return 0
        fi
        for ((i=0;i<4;i++)); do
            after=$(vpn_generation) || die "VPN stopped during probe"
            [[ "$before" == "$after" ]] || die "VPN changed during probe"
            if python3 scripts/split-health.py "$PROXY_IP" "$protected" "$protected_tls" &&
                python3 scripts/split-health.py "$PROXY_IP" "$direct" "$direct_tls"; then
                after=$(vpn_generation) || die "VPN stopped during probe"
                [[ "$before" == "$after" ]] || die "VPN changed during probe"
                echo "Split VPN and direct configured probes passed (verify exit routes separately)"
                return 0
            fi
            sleep 2
        done
        die "Split connectivity probe failed; VPN-selected destinations never fall back to direct"
    fi
    grep -Fxq 'MODE=vpn' <<<"$actual" || die "Proxy not in VPN mode"
    validate_attachment "$PROXY" "$NETWORK" "$TRANSIT" || die "Proxy is not VPN-only"
    no_default "$PROXY" || die "Unexpected proxy default route"
    validate_attachment "$VPN" "$TRANSIT" "$VPN_UPLINK" || die "Unexpected VPN topology"
    for ((i=0;i<4;i++)); do
        after=$(vpn_generation) || die "VPN stopped or replaced during probe"
        [[ "$before" == "$after" ]] || die "VPN changed during probe"
        if podman exec --user dev "$NAME" curl -q --noproxy '' \
            -x "http://$PROXY_IP:3128" -fsS --connect-timeout 30 --max-time 35 \
            https://example.com/ -o /dev/null; then
            after=$(vpn_generation) || die "VPN stopped during probe"
            [[ "$before" == "$after" ]] || die "VPN changed during probe"
            echo "VPN-only HTTPS probe passed"
            return 0
        fi
        sleep 2
    done
    die "VPN HTTPS probe failed; no direct fallback. Inspect VPN/proxy logs or run make vpn-off."
}
vpn_status() {
    if ! running "$PROXY"; then
        if running "$VPN"; then echo "VPN adapter running, proxy unavailable"; return 1; fi
        if exists "$PROXY" || exists "$VPN"; then
            echo "VPN inactive but stopped containers remain; run make vpn-off" >&2
            return 1
        fi
        echo "VPN offline (no egress proxy or adapter)"
        return 0
    fi
    local actual
    actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$PROXY")
    if grep -Fxq 'MODE=direct' <<<"$actual"; then
        validate_attachment "$PROXY" "$NETWORK" "$UPLINK" || die "Unexpected direct proxy topology"
        if running "$VPN"; then die "Inconsistent direct mode: VPN adapter still running"; fi
        echo "VPN disabled: direct proxy mode is active"
        return 0
    fi
    if grep -Fxq 'MODE=split' <<<"$actual" && ! running "$VPN"; then
        local direct direct_tls
        direct=$(sed -n 's/^DIRECT_SPLIT_PROBE=//p' <<<"$actual")
        validate_attachment "$PROXY" "$NETWORK" "$TRANSIT" "$UPLINK" || die "Bad split proxy topology"
        python3 scripts/split-topology.py "$PROXY" "$UPLINK" "${direct:-1.1.1.1:443}"
        if [[ -z "$direct" ]]; then
            echo "Split mode degraded: VPN adapter stopped; direct connectivity not tested (no probe)" >&2
        elif python3 scripts/split-health.py "$PROXY_IP" "$direct" "$(sed -n 's/^DIRECT_SPLIT_TLS_NAME=//p' <<<"$actual")"; then
            echo "Split mode degraded: VPN adapter stopped; configured direct path available" >&2
        else
            echo "Split mode degraded: VPN adapter stopped; direct probe also failed" >&2
        fi
        return 1
    fi
    vpn_probe
}

# The runtime mode alone cannot distinguish inclusion vs exception policies.
validate_split_runtime() {
    local actual
    actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$PROXY") || return 1
    grep -Fxq 'MODE=split' <<<"$actual" &&
        grep -Fxq "VPN_SPLIT_CIDRS=${VPN_SPLIT_CIDRS[*]}" <<<"$actual" &&
        grep -Fxq "DIRECT_SPLIT_CIDRS=${DIRECT_SPLIT_CIDRS[*]}" <<<"$actual" &&
        grep -Fxq "VPN_SPLIT_PROBE=$VPN_SPLIT_PROBE" <<<"$actual" &&
        grep -Fxq "DIRECT_SPLIT_PROBE=$DIRECT_SPLIT_PROBE" <<<"$actual" &&
        grep -Fxq "VPN_SPLIT_TLS_NAME=${VPN_SPLIT_TLS_NAME:-}" <<<"$actual" &&
        grep -Fxq "DIRECT_SPLIT_TLS_NAME=${DIRECT_SPLIT_TLS_NAME:-}" <<<"$actual" ||
        die "Runtime split policy differs from config.sh; apply make vpn-on first"
}
