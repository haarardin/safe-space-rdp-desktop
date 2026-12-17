package main

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

type controlDevice interface {
	IpcGet() (string, error)
	IpcSet(string) error
}

type peerStatus struct {
	endpoint netip.AddrPort
	handshake int64
	rx, tx uint64
}

// The raw UAPI contains secret keys. Extract only the status fields;
// map keys are used internally to associate peers, never printed.
func parseStatus(raw string) map[string]peerStatus {
	out := make(map[string]peerStatus)
	var key string
	var p peerStatus
	flush := func() {
		if key != "" {
			out[key] = p
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch name {
		case "public_key":
			flush()
			key, p = value, peerStatus{}
		case "endpoint":
			p.endpoint, _ = netip.ParseAddrPort(value)
		case "last_handshake_time_sec":
			p.handshake, _ = strconv.ParseInt(value, 10, 64)
		case "rx_bytes":
			p.rx, _ = strconv.ParseUint(value, 10, 64)
		case "tx_bytes":
			p.tx, _ = strconv.ParseUint(value, 10, 64)
		}
	}
	flush()
	return out
}

const staleHandshake = 180 * time.Second

func refreshPeers(ctx context.Context, dev controlDevice, cfg profile, lookup lookupIP, now time.Time) {
	raw, err := dev.IpcGet()
	if err != nil {
		log.Print("Cannot read AWG peer status")
		return
	}
	status := parseStatus(raw)
	for i, peer := range cfg.peers {
		if ctx.Err() != nil {
			return
		}
		p, ok := status[peer.key]
		if !ok {
			log.Printf("Peer[%d]: status unavailable", i+1)
			continue
		}
		age := "never"
		stale := true
		if p.handshake > 0 {
			elapsed := now.Sub(time.Unix(p.handshake, 0))
			age = elapsed.Round(time.Second).String()
			stale = elapsed > staleHandshake
		}
		log.Printf("Peer[%d]: last_handshake=%s rx_bytes=%d tx_bytes=%d", i+1, age, p.rx, p.tx)
		host, _, err := endpointParts(peer.endpoint)
		if err != nil || !stale {
			continue
		}
		if _, err := netip.ParseAddr(host); err == nil {
			continue // Numeric endpoints do not depend on DNS.
		}
		candidates, err := resolveEndpoint(ctx, peer.endpoint, lookup)
		if err != nil {
			log.Printf("Peer[%d]: Endpoint DNS refresh failed; retaining current endpoint", i+1)
			continue
		}
		next := nextEndpoint(p.endpoint, candidates)
		if !next.IsValid() || next == p.endpoint || ctx.Err() != nil {
			continue
		}
		// Update only this existing peer's Endpoint, never its keys or
		// AllowedIPs. The old route is not replaced by a direct TCP path.
		update := fmt.Sprintf("public_key=%s\nupdate_only=true\nendpoint=%s\n", peer.key, next)
		if err := dev.IpcSet(update); err != nil {
			log.Printf("Peer[%d]: AWG rejected Endpoint refresh", i+1)
			continue
		}
		log.Printf("Peer[%d]: updated numeric Endpoint after stale/missing handshake", i+1)
	}
}

func monitor(ctx context.Context, dev controlDevice, cfg profile, lookup lookupIP, stats *socksStats) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			log.Printf("SOCKS CONNECT attempts=%d dial_failures=%d", stats.attempts.Load(), stats.failures.Load())
			refreshCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			refreshPeers(refreshCtx, dev, cfg, lookup, now)
			cancel()
		}
	}
}
