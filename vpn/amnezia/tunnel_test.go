package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun/netstack"
)

// Two real official userspace devices exchange packets over local UDP.
// The public-looking destination exists only in the server's netstack;
// the test uses no external server, DNS or real VPN credentials.
func TestUserspaceTunnelSOCKS(t *testing.T) {
	makeDevice := func(addr netip.Addr) (*device.Device, *netstack.Net, string, uint16) {
		t.Helper()
		private, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		tun, stack, err := netstack.CreateNetTUN([]netip.Addr{addr}, nil, 1420)
		if err != nil {
			t.Fatal(err)
		}
		dev := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
		t.Cleanup(dev.Close)
		if dev.IpcSet("private_key="+hex.EncodeToString(private.Bytes())+"\n") != nil || dev.Up() != nil {
			t.Fatal("cannot start loopback test device")
		}
		raw, err := dev.IpcGet()
		if err != nil {
			t.Fatal("cannot inspect loopback device")
		}
		var port uint64
		for _, line := range strings.Split(raw, "\n") {
			if p, ok := strings.CutPrefix(line, "listen_port="); ok {
				port, _ = strconv.ParseUint(p, 10, 16)
			}
		}
		if port == 0 {
			t.Fatal("missing loopback test UDP port")
		}
		return dev, stack, hex.EncodeToString(private.PublicKey().Bytes()), uint16(port)
	}
	server, serverStack, serverKey, serverPort := makeDevice(netip.MustParseAddr("8.8.8.8"))
	client, clientStack, clientKey, clientPort := makeDevice(netip.MustParseAddr("10.77.0.2"))
	setPeer := func(d *device.Device, key, allowed string, port uint16) {
		t.Helper()
		if err := d.IpcSet(fmt.Sprintf("public_key=%s\nendpoint=127.0.0.1:%d\nallowed_ip=%s\n", key, port, allowed)); err != nil {
			t.Fatal("cannot set loopback test peer")
		}
	}
	setPeer(server, clientKey, "10.77.0.2/32", clientPort)
	setPeer(client, serverKey, "8.8.8.8/32", serverPort)

	ln, err := serverStack.ListenTCPAddrPort(netip.MustParseAddrPort("8.8.8.8:443"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(15*time.Second))
		var msg [5]byte
		if _, err := io.ReadFull(c, msg[:]); err == nil {
			c.Write(msg[:])
		}
	}()
	defer func() {
		ln.Close()
		<-done
	}()
	c, stats := socksClient(t, func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		return clientStack.DialContextTCPAddrPort(ctx, dst)
	})
	c.SetDeadline(time.Now().Add(15*time.Second))
	exchange(t, c, []byte{5, 1, 0}, 2)
	if r := exchange(t, c, []byte{5, 1, 0, 1, 8, 8, 8, 8, 1, 187}, 10); r[1] != 0 {
		t.Fatal("official userspace tunnel did not connect")
	}
	if r := exchange(t, c, []byte("hello"), 5); string(r) != "hello" {
		t.Fatal("tunneled TCP data not returned")
	}
	raw, err := client.IpcGet()
	if err != nil {
		t.Fatal("cannot read handshake")
	}
	state := parseStatus(raw)[serverKey]
	if state.handshake <= 0 || state.rx == 0 || state.tx == 0 || stats.failures.Load() != 0 {
		t.Fatal("missing real handshake or traffic statistics")
	}
}
