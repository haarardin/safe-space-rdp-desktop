package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

type lookupIP func(context.Context, string, string) ([]netip.Addr, error)

func endpointParts(endpoint string) (string, uint16, error) {
	host, portText, err := net.SplitHostPort(endpoint)
	port, portErr := strconv.ParseUint(portText, 10, 16)
	if err != nil || portErr != nil || port == 0 || host == "" {
		return "", 0, fmt.Errorf("invalid host or port")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() {
			return "", 0, fmt.Errorf("Endpoint must use IPv4")
		}
		return host, uint16(port), nil
	}
	name := strings.TrimSuffix(host, ".")
	if len(name) > 253 {
		return "", 0, fmt.Errorf("invalid DNS name")
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", 0, fmt.Errorf("invalid DNS name")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return "", 0, fmt.Errorf("invalid DNS name")
			}
		}
	}
	return host, uint16(port), nil
}

// The only resolver on the outer network is used for trusted profile
// Endpoints. SOCKS requests never use this resolver or a host TCP dialer.
func resolveEndpoint(ctx context.Context, endpoint string, lookup lookupIP) ([]netip.AddrPort, error) {
	host, port, err := endpointParts(endpoint)
	if err != nil {
		return nil, err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.AddrPort{netip.AddrPortFrom(ip, port)}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ips, err := lookup(ctx, "ip4", strings.TrimSuffix(host, ".")+".")
	if err != nil {
		// Avoid printing names or extended resolver error strings.
		return nil, fmt.Errorf("Endpoint DNS lookup failed: %w", ctxOrLookupError(ctx))
	}
	var out []netip.AddrPort
	seen := make(map[netip.Addr]bool)
	for _, ip := range ips {
		if !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() || seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, netip.AddrPortFrom(ip, port))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Endpoint has no usable IPv4 address")
	}
	return out, nil
}

func ctxOrLookupError(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("resolver returned an error")
}

// Prefer the next candidate only on stale/missing handshakes. If the
// current endpoint disappeared from DNS, use the first new answer.
func nextEndpoint(current netip.AddrPort, candidates []netip.AddrPort) netip.AddrPort {
	if len(candidates) == 0 {
		return current
	}
	// DNS can reorder answers on every lookup. Stable failover order
	// avoids repeatedly choosing the same small subset of candidates.
	ordered := slices.Clone(candidates)
	slices.SortFunc(ordered, func(a, b netip.AddrPort) int {
		return a.Compare(b)
	})
	for i, candidate := range ordered {
		if candidate == current {
			return ordered[(i+1)%len(ordered)]
		}
	}
	return ordered[0]
}
