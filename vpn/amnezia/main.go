package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun/netstack"
)

func main() {
	path := flag.String("config", "", "mounted AmneziaWG profile (.conf or vpn://)")
	listen := flag.String("socks-listen", "", "private transit IPv4 address:1080")
	// Accept the old bundled adapter's argument, but do not expose HTTP.
	http := flag.String("http-listen", "", "must be empty")
	flag.Parse()
	if *path == "" || *http != "" {
		log.Fatal("config is required; HTTP listener is not supported")
	}
	addr, err := netip.ParseAddrPort(*listen)
	if err != nil || !addr.Addr().Is4() || !addr.Addr().IsPrivate() || addr.Port() != 1080 {
		log.Fatal("SOCKS listener must be a private IPv4 transit address on port 1080")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path, addr); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path string, addr netip.AddrPort) error {
	cfg, err := readProfile(path)
	if err != nil {
		return err
	}
	lookup := net.DefaultResolver.LookupNetIP
	bootstrap, cancel := context.WithTimeout(ctx, 20*time.Second)
	endpoints := make([]netip.AddrPort, len(cfg.peers))
	for i, peer := range cfg.peers {
		candidates, err := resolveEndpoint(bootstrap, peer.endpoint, lookup)
		if err != nil {
			cancel()
			return fmt.Errorf("Peer[%d]: %w", i+1, err)
		}
		endpoints[i] = candidates[0]
		log.Printf("Peer[%d]: Endpoint resolved to numeric IPv4", i+1)
	}
	cancel()
	ipc, err := cfg.ipc(endpoints)
	if err != nil {
		return err
	}
	tun, stack, err := netstack.CreateNetTUN(cfg.addresses, cfg.dns, cfg.mtu)
	if err != nil {
		return fmt.Errorf("cannot create userspace AWG network stack")
	}
	// The engine's detailed UAPI errors can include config values, and
	// IpcGet includes private keys. Only log sanitized application status.
	dev := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	defer dev.Close()
	if err := dev.IpcSet(ipc); err != nil {
		return fmt.Errorf("AWG rejected protocol configuration; verify profile parameters and version")
	}
	if err := dev.Up(); err != nil {
		return fmt.Errorf("cannot bring up userspace AWG device")
	}
	log.Printf("Userspace AWG initialized (peers=%d mtu=%d); handshake not yet verified", len(cfg.peers), cfg.mtu)

	ln, err := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(addr))
	if err != nil {
		return fmt.Errorf("cannot bind SOCKS5 transit listener")
	}
	defer ln.Close()
	log.Printf("SOCKS5 proxy listening on %s", ln.Addr())
	monitorCtx, stopMonitor := context.WithCancel(ctx)
	monitorDone := make(chan struct{})
	stats := &socksStats{}
	go func() {
		defer close(monitorDone)
		monitor(monitorCtx, dev, cfg, lookup, stats)
	}()
	defer func() {
		stopMonitor()
		<-monitorDone
	}()
	// All requests are numeric and enter the tunnel's network stack.
	// No use of net.Dial or DNS for client traffic, including on failure.
	return serveSOCKS(ctx, ln, func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		return stack.DialContextTCPAddrPort(ctx, dst)
	}, stats)
}
