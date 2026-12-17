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
	endpoint               netip.AddrPort
	handshake, handshakeNS int64
	rx, tx                 uint64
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
		case "last_handshake_time_nsec":
			p.handshakeNS, _ = strconv.ParseInt(value, 10, 64)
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

// A configured AWG rekey interval can exceed staleHandshake. Recent
// authenticated receive traffic is a separate sign that the peer is alive.
func receivedSince(current, previous peerStatus) bool {
	return current.rx != previous.rx ||
		current.handshake != previous.handshake ||
		current.handshakeNS != previous.handshakeNS
}

func refreshPeers(ctx context.Context, dev controlDevice, cfg profile, lookup lookupIP, now time.Time, previous map[string]peerStatus, start int) (map[string]peerStatus, int) {
	raw, err := dev.IpcGet()
	if err != nil {
		log.Print("Cannot read AWG peer status")
		return previous, start
	}
	status := parseStatus(raw)
	n := len(cfg.peers)
	if n == 0 {
		return status, 0
	}
	start %= n
	for i, peer := range cfg.peers {
		p, ok := status[peer.key]
		if !ok {
			log.Printf("Peer[%d]: status unavailable", i+1)
			continue
		}
		age := "never"
		if p.handshake > 0 {
			age = now.Sub(time.Unix(p.handshake, p.handshakeNS)).Round(time.Second).String()
		}
		log.Printf("Peer[%d]: last_handshake=%s rx_bytes=%d tx_bytes=%d", i+1, age, p.rx, p.tx)
	}
	for offset := 0; offset < n; offset++ {
		i := (start + offset) % n
		if ctx.Err() != nil {
			// Do not starve later peers when earlier DNS lookups consume
			// the entire refresh budget; resume here on the next tick.
			return status, i
		}
		peer := cfg.peers[i]
		p, ok := status[peer.key]
		if !ok {
			continue
		}
		if p.handshake > 0 && now.Sub(time.Unix(p.handshake, p.handshakeNS)) <= staleHandshake {
			continue
		}
		if old, ok := previous[peer.key]; ok {
			if receivedSince(p, old) {
				continue
			}
		} else if p.handshake > 0 || p.rx != 0 {
			// Establish a baseline before changing an already-used peer.
			continue
		}
		host, _, err := endpointParts(peer.endpoint)
		if err != nil {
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
		// DNS can take seconds. Re-read state so we don't overwrite a
		// recovered peer or an endpoint changed by authenticated roaming.
		raw, err := dev.IpcGet()
		if err != nil {
			log.Printf("Peer[%d]: cannot recheck status; retaining current endpoint", i+1)
			continue
		}
		latest, ok := parseStatus(raw)[peer.key]
		if !ok || ctx.Err() != nil {
			continue
		}
		status[peer.key] = latest
		if receivedSince(latest, p) || latest.endpoint != p.endpoint {
			continue
		}
		// The check and the UAPI write are not atomic with the engine's
		// roaming logic, but the window no longer includes DNS latency.
		update := fmt.Sprintf("public_key=%s\nupdate_only=true\nendpoint=%s\n", peer.key, next)
		if err := dev.IpcSet(update); err != nil {
			log.Printf("Peer[%d]: AWG rejected Endpoint refresh", i+1)
			continue
		}
		log.Printf("Peer[%d]: updated numeric Endpoint after stale/missing handshake", i+1)
	}
	return status, (start + 1) % n
}

func monitor(ctx context.Context, dev controlDevice, cfg profile, lookup lookupIP, stats *socksStats) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var previous map[string]peerStatus
	start := 0
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			log.Printf("SOCKS CONNECT attempts=%d dial_failures=%d rejected=%d active=%d tx_bytes=%d rx_bytes=%d relay_errors=%d idle_expired=%d lifetime_expired=%d",
				stats.attempts.Load(), stats.failures.Load(), stats.rejected.Load(), stats.relay.active.Load(),
				stats.relay.sent.Load(), stats.relay.received.Load(), stats.relay.errors.Load(),
				stats.relay.idleExpired.Load(), stats.relay.lifetimeExpired.Load())
			refreshCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			previous, start = refreshPeers(refreshCtx, dev, cfg, lookup, now, previous, start)
			cancel()
		}
	}
}
