package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"
)

func socksClient(t *testing.T, dial tunnelDial) (net.Conn, *socksStats) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	client, server := net.Pipe()
	stats := &socksStats{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		handleSOCKS(ctx, server, dial, stats)
	}()
	t.Cleanup(func() {
		cancel()
		client.Close()
		select {
		case <-done:
		case <-time.After(2*time.Second):
			t.Error("SOCKS handler did not stop")
		}
	})
	client.SetDeadline(time.Now().Add(3*time.Second))
	return client, stats
}

func exchange(t *testing.T, c net.Conn, request []byte, n int) []byte {
	t.Helper()
	if err := writeAll(c, request); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	return buf
}

func TestSOCKSRelay(t *testing.T) {
	client, stats := socksClient(t, func(_ context.Context, dst netip.AddrPort) (net.Conn, error) {
		if dst.String() != "8.8.8.8:443" {
			return nil, errors.New("unexpected target")
		}
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			msg := make([]byte, 5)
			if _, err := io.ReadFull(b, msg); err == nil {
				b.Write(msg)
			}
		}()
		return a, nil
	})
	if r := exchange(t, client, []byte{5, 1, 0}, 2); r[1] != 0 {
		t.Fatal("auth failed")
	}
	if r := exchange(t, client, []byte{5, 1, 0, 1, 8, 8, 8, 8, 1, 187}, 10); r[1] != 0 {
		t.Fatal("CONNECT failed")
	}
	if r := exchange(t, client, []byte("hello"), 5); string(r) != "hello" {
		t.Fatal("relay failed")
	}
	if stats.attempts.Load() != 1 || stats.failures.Load() != 0 {
		t.Fatal("unexpected dial counters")
	}
}

func TestSOCKSFailureNeverFallsBack(t *testing.T) {
	client, stats := socksClient(t, func(context.Context, netip.AddrPort) (net.Conn, error) {
		return nil, errors.New("tunnel offline")
	})
	exchange(t, client, []byte{5, 1, 0}, 2)
	if r := exchange(t, client, []byte{5, 1, 0, 1, 8, 8, 8, 8, 1, 187}, 10); r[1] != 4 {
		t.Fatal("failed tunnel returned success")
	}
	if stats.attempts.Load() != 1 || stats.failures.Load() != 1 {
		t.Fatal("unexpected dial counters")
	}
}

func TestSOCKSDeniesUnsupportedRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		request []byte
		code byte
	}{
		{"domain", []byte{5, 1, 0, 3}, 8},
		{"ipv6", []byte{5, 1, 0, 4}, 8},
		{"udp", []byte{5, 3, 0, 1}, 7},
		{"LAN", []byte{5, 1, 0, 1, 192, 168, 88, 1, 0, 80}, 2},
		{"zero-port", []byte{5, 1, 0, 1, 8, 8, 8, 8, 0, 0}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, stats := socksClient(t, func(context.Context, netip.AddrPort) (net.Conn, error) {
				return nil, errors.New("unexpected dial")
			})
			exchange(t, client, []byte{5, 1, 0}, 2)
			if r := exchange(t, client, tc.request, 10); r[1] != tc.code {
				t.Fatal("incorrect denial")
			}
			if stats.attempts.Load() != 0 {
				t.Fatal("denied request was dialed")
			}
		})
	}
}

func TestSOCKSRejectsAuthentication(t *testing.T) {
	client, stats := socksClient(t, nil)
	if r := exchange(t, client, []byte{5, 1, 2}, 2); r[1] != 255 || stats.attempts.Load() != 0 {
		t.Fatal("unsupported auth not rejected")
	}
}
