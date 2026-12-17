package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type tunnelDial func(context.Context, netip.AddrPort) (net.Conn, error)

type socksStats struct {
	attempts, failures atomic.Uint64
}

// Defense in depth: the egress proxy also checks the host route/block
// snapshot and split policy. The adapter only accepts numeric public IPv4.
var reserved = func() []netip.Prefix {
	var result []netip.Prefix
	for _, s := range strings.Fields("0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12 192.0.0.0/24 192.0.2.0/24 192.88.99.0/24 192.168.0.0/16 198.18.0.0/15 198.51.100.0/24 203.0.113.0/24 224.0.0.0/3") {
		result = append(result, netip.MustParsePrefix(s))
	}
	return result
}()

func allowedDestination(addr netip.AddrPort) bool {
	if !addr.Addr().Is4() || !addr.Addr().IsGlobalUnicast() || addr.Port() == 0 {
		return false
	}
	for _, p := range reserved {
		if p.Contains(addr.Addr()) {
			return false
		}
	}
	return true
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func reply(w io.Writer, code byte) error {
	// No bind address is advertised because the transport is userspace.
	return writeAll(w, []byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
}

func serveSOCKS(ctx context.Context, ln net.Listener, dial tunnelDial, stats *socksStats) error {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer func() {
		cancel()
		ln.Close()
		stop()
		workers.Wait()
	}()
	slots := make(chan struct{}, 128)
	for {
		client, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("SOCKS listener failed")
		}
		select {
		case slots <- struct{}{}:
			workers.Add(1)
			go func(c net.Conn) {
				defer workers.Done()
				defer func() { <-slots }()
				handleSOCKS(ctx, c, dial, stats)
			}(client)
		default:
			client.Close()
		}
	}
}

func handleSOCKS(ctx context.Context, client net.Conn, dial tunnelDial, stats *socksStats) {
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	if client.SetDeadline(time.Now().Add(10*time.Second)) != nil {
		return
	}
	var greeting [2]byte
	if _, err := io.ReadFull(client, greeting[:]); err != nil || greeting[0] != 5 || greeting[1] == 0 {
		return
	}
	methods := make([]byte, int(greeting[1]))
	if _, err := io.ReadFull(client, methods); err != nil {
		return
	}
	accepted := false
	for _, method := range methods {
		accepted = accepted || method == 0
	}
	if !accepted {
		writeAll(client, []byte{5, 255})
		return
	}
	if writeAll(client, []byte{5, 0}) != nil {
		return
	}
	var request [4]byte
	if _, err := io.ReadFull(client, request[:]); err != nil || request[0] != 5 || request[2] != 0 {
		return
	}
	if request[1] != 1 {
		reply(client, 7) // only CONNECT, no BIND or UDP ASSOCIATE
		return
	}
	if request[3] != 1 {
		reply(client, 8) // reject domain names and IPv6, never resolve them
		return
	}
	var raw [6]byte
	if _, err := io.ReadFull(client, raw[:]); err != nil {
		return
	}
	dst := netip.AddrPortFrom(netip.AddrFrom4([4]byte(raw[:4])), binary.BigEndian.Uint16(raw[4:]))
	if !allowedDestination(dst) {
		reply(client, 2)
		return
	}
	stats.attempts.Add(1)
	// Bound both the dial and the reply so the 20s outer SOCKS timeout
	// can receive a negative result rather than wait for a long handshake.
	if client.SetDeadline(time.Now().Add(17*time.Second)) != nil {
		return
	}
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	upstream, err := dial(dialCtx, dst)
	cancel()
	if err != nil {
		stats.failures.Add(1)
		reply(client, 4)
		return
	}
	defer upstream.Close()
	stopUpstream := context.AfterFunc(ctx, func() { upstream.Close() })
	defer stopUpstream()
	if reply(client, 0) != nil {
		return
	}
	deadline := time.Now().Add(12*time.Hour)
	if client.SetDeadline(deadline) != nil || upstream.SetDeadline(deadline) != nil {
		return
	}
	relay(client, upstream)
}

// Preserve TCP half-close, but terminate both sides on a copy failure.
func relay(a, b net.Conn) {
	done := make(chan struct{})
	copyHalf := func(dst, src net.Conn) {
		if _, err := io.Copy(dst, src); err == nil {
			if half, ok := dst.(interface{ CloseWrite() error }); ok {
				if half.CloseWrite() == nil {
					return
				}
			}
		}
		a.Close()
		b.Close()
	}
	go func() {
		defer close(done)
		copyHalf(a, b)
	}()
	copyHalf(b, a)
	<-done
}
