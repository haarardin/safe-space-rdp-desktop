#!/usr/bin/env bash
# Sourced by the Makefile; not a standalone launcher.
egress() {
    local mode=$1 blocked
    validate_mode "$mode"
    # Remove old route first. A failed switch never restores direct egress.
    remove "$PROXY"
    remove "$VPN"
    network
    [[ $mode != offline ]] || { echo "Offline: no egress gateway"; return; }
    if running "$NAME"; then
        validate_attachment "$NAME" "$NETWORK" || die "Desktop network differs; run make up"
        local actual
        actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$NAME")
        grep -Fxq "SAFE_PROXY_IP=$PROXY_IP" <<<"$actual" || die "Desktop proxy IP changed; run make up"
    fi
    podman image exists "$PROXY_IMAGE" || die "Run make build first"
    python3 scripts/networks.py ensure "$UPLINK" "$UPLINK_SUBNET" outbound
    blocked=$(python3 scripts/networks.py blocks "${EXTRA_BLOCK_CIDRS[@]}")
    local opts=(--network "$NETWORK:ip=$PROXY_IP")
    local vars=(-e "MODE=$mode" -e "LISTEN=$PROXY_IP:3128" -e "CLIENT_SUBNET=$INTERNAL_SUBNET"
                -e "BLOCK_CIDRS=$blocked" -e "DNS_IP=$DNS_IP")
    if [[ $mode == vpn ]]; then
        python3 scripts/networks.py ensure "$TRANSIT" "$TRANSIT_SUBNET" internal
        [[ -s "$VPN_CONFIG" ]] || die "Missing VPN_CONFIG"
        podman image exists "$VPN_IMAGE" || die "Build provider: make vpn-build"
        local args=() arg
        case "$VPN_PROVIDER" in
            amnezia) args=(-config /run/secrets/vpn-config -socks-listen "$VPN_IP:1080" -http-listen "") ;;
            custom)
                for arg in "${VPN_ARGS[@]}"; do
                    arg=${arg//@TRANSIT_IP@/$VPN_IP}
                    args+=("${arg//@CONFIG@/\/run\/secrets\/vpn-config}")
                done
                ;;
            *) die "Unknown VPN_PROVIDER" ;;
        esac
        podman secret create --replace "$VPN_SECRET" "$VPN_CONFIG" >/dev/null
        podman run -d --name "$VPN" --network "$TRANSIT:ip=$VPN_IP" --network "$UPLINK" \
            --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges \
            --sysctl net.ipv4.ip_forward=0 --sysctl net.ipv6.conf.all.forwarding=0 \
            --read-only --http-proxy=false --no-hosts \
            --secret "$VPN_SECRET,target=vpn-config,uid=65532,gid=65532,mode=0400" \
            "$VPN_IMAGE" "${args[@]}" >/dev/null
        if ! validate_attachment "$VPN" "$TRANSIT" "$UPLINK" || ! running "$VPN"; then
            remove "$VPN"; die "Bad VPN adapter topology or startup"
        fi
        opts+=(--network "$TRANSIT")
        vars+=(-e "SOCKS_UPSTREAM=$VPN_IP:1080" -e "TRANSIT_SUBNET=$TRANSIT_SUBNET")
    else
        opts+=(--network "$UPLINK")
    fi
    if ! podman run -d --name "$PROXY" "${opts[@]}" "${vars[@]}" \
        --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges \
        --sysctl net.ipv4.ip_forward=0 --sysctl net.ipv6.conf.all.forwarding=0 \
        --read-only --http-proxy=false --no-hosts "$PROXY_IMAGE" >/dev/null; then
        remove "$VPN"; die "Proxy startup failed; no egress"
    fi
    if [[ $mode == vpn ]]; then
        if ! validate_attachment "$PROXY" "$NETWORK" "$TRANSIT" || ! no_default "$PROXY"; then remove "$PROXY"; remove "$VPN"; die "Bad VPN proxy topology"; fi
    else
        if ! validate_attachment "$PROXY" "$NETWORK" "$UPLINK"; then remove "$PROXY"; die "Bad direct proxy topology"; fi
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
        remove "$PROXY"; remove "$VPN"; die "Egress proxy failed to listen"
    fi
    echo "Egress mode: $mode"
}

# A listening proxy alone does not establish that the VPN tunnel works.
vpn_probe() {
    local actual
    running "$NAME" || die "Desktop is not running"
    running "$PROXY" || die "VPN proxy is not running"
    running "$VPN" || die "VPN adapter is not running"
    validate_attachment "$NAME" "$NETWORK" || die "Unsafe desktop topology"
    no_default "$NAME" || die "Unexpected desktop default route"
    validate_attachment "$PROXY" "$NETWORK" "$TRANSIT" || die "Proxy is not VPN-only"
    no_default "$PROXY" || die "Unexpected proxy default route"
    validate_attachment "$VPN" "$TRANSIT" "$UPLINK" || die "Unexpected VPN topology"
    actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$PROXY")
    grep -Fxq 'MODE=vpn' <<<"$actual" || die "Proxy not in VPN mode"
    local i
    for ((i=0;i<4;i++)); do
        if podman exec --user dev "$NAME" curl --noproxy '' \
            -x "http://$PROXY_IP:3128" -fsS --connect-timeout 10 --max-time 35 \
            https://example.com/ -o /dev/null; then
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
        echo "VPN offline (no running egress proxy or adapter)"
        return 0
    fi
    local actual
    actual=$(podman inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$PROXY")
    if grep -Fxq 'MODE=direct' <<<"$actual"; then
        echo "VPN disabled: direct proxy mode is active"
        return 0
    fi
    vpn_probe
}
