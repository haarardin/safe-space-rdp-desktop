package main

import (
	"context"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"math/big"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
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
	makeDevice := func(addr netip.Addr) (*device.Device, *netstack.Net, string, string, uint16) {
		t.Helper()
		private, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		tun, stack, err := netstack.CreateNetTUN([]netip.Addr{addr}, nil, 1100)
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
		return dev, stack, base64.StdEncoding.EncodeToString(private.Bytes()), hex.EncodeToString(private.PublicKey().Bytes()), uint16(port)
	}
	server, serverStack, serverPrivate, serverKey, serverPort := makeDevice(netip.MustParseAddr("8.8.8.8"))
	client, clientStack, clientPrivate, clientKey, clientPort := makeDevice(netip.MustParseAddr("10.77.0.2"))
	setPeer := func(d *device.Device, private, addr, key, allowed string, port uint16) {
		t.Helper()
		// Exercise the real INI parser and UAPI renderer with a non-default
		// AWG profile, not just a WireGuard-compatible hand-built UAPI.
		publicBytes, _ := hex.DecodeString(key)
		ini := fmt.Sprintf("[Interface]\nPrivateKey=%s\nAddress=%s\nMTU=1100\nJc=4\nJmin=40\nJmax=70\nS1=16\nS2=16\nS3=16\nS4=16\nH1=12345-12350\nH2=23456-23460\nH3=34567-34570\nH4=45678-45680\nHeaderProtectionKey=%s\n[Peer]\nPublicKey=%s\nEndpoint=fixture.example.test:%d\nAllowedIPs=%s\n", private, addr, base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32))), base64.StdEncoding.EncodeToString(publicBytes), port, allowed)
		cfg, err := decodeProfile([]byte(ini))
		if err != nil {
			t.Fatal("profile rejected", err)
		}
		endpoints, err := resolveEndpoint(context.Background(), cfg.peers[0].endpoint, func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		})
		if err != nil {
			t.Fatal("test Endpoint not resolved", err)
		}
		ipc, err := cfg.ipc(endpoints)
		if err != nil || d.IpcSet(ipc) != nil {
			t.Fatal("cannot set parsed AWG loopback profile")
		}
	}
	setPeer(server, serverPrivate, "8.8.8.8/32", clientKey, "10.77.0.2/32", clientPort)
	setPeer(client, clientPrivate, "10.77.0.2/32", serverKey, "8.8.8.8/32", serverPort)

	ln, err := serverStack.ListenTCPAddrPort(netip.MustParseAddrPort("8.8.8.8:443"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// Larger certificate chain/records plus bidirectional data verify the
	// same userspace transport used by HTTPS, at the conservative MTU.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil { t.Fatal(err) }
	certTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName:"fixture.example.test"},
		DNSNames: []string{"fixture.example.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid:true, IsCA:true,
		ExtraExtensions: []pkix.Extension{{Id:asn1.ObjectIdentifier{1,2,3,4,5},Value:bytes.Repeat([]byte{0x42},4096)}},
	}
	der, err := x509.CreateCertificate(rand.Reader, certTemplate, certTemplate, &key.PublicKey, key)
	if err != nil { t.Fatal(err) }
	cert, err := x509.ParseCertificate(der)
	if err != nil { t.Fatal(err) }
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	payload := bytes.Repeat([]byte("awg-segmented-tls"), 32768)
	for _, version := range []uint16{tls.VersionTLS12,tls.VersionTLS13} {
		serverErr := make(chan error,1)
		go func(){
			c, err := ln.Accept()
			if err != nil {serverErr<-err;return}
			defer c.Close()
			c.SetDeadline(time.Now().Add(30*time.Second))
			tlsConn:=tls.Server(c,&tls.Config{Certificates:[]tls.Certificate{{Certificate:[][]byte{der},PrivateKey:key}},MinVersion:version,MaxVersion:version})
			defer tlsConn.Close()
			data:=make([]byte,len(payload))
			if _,err=io.ReadFull(tlsConn,data);err==nil {
				if !bytes.Equal(data,payload){serverErr<-fmt.Errorf("upload differs");return}
				err=writeAll(tlsConn,data)
			}
			serverErr<-err
		}()
		c, stats := socksClient(t, func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
			return clientStack.DialContextTCPAddrPort(ctx, dst)
		})
		c.SetDeadline(time.Now().Add(30*time.Second))
		exchange(t,c,[]byte{5,1,0},2)
		if r:=exchange(t,c,[]byte{5,1,0,1,8,8,8,8,1,187},10);r[1]!=0{
			t.Fatal("official userspace tunnel did not connect")
		}
		tlsConn:=tls.Client(c,&tls.Config{RootCAs:roots,ServerName:"fixture.example.test",MinVersion:version,MaxVersion:version})
		if err:=tlsConn.Handshake();err!=nil{t.Fatalf("TLS %x handshake: %v",version,err)}
		if err:=writeAll(tlsConn,payload);err!=nil{t.Fatal(err)}
		got:=make([]byte,len(payload))
		if _,err:=io.ReadFull(tlsConn,got);err!=nil||!bytes.Equal(got,payload){t.Fatalf("TLS %x echo: %v",version,err)}
		tlsConn.Close()
		if err:=<-serverErr;err!=nil{t.Fatal(err)}
		if stats.failures.Load()!=0{t.Fatal("SOCKS dial failure")}
	}
	raw, err := client.IpcGet()
	if err != nil {
		t.Fatal("cannot read handshake")
	}
	state := parseStatus(raw)[serverKey]
	if state.handshake <= 0 || state.rx == 0 || state.tx == 0 {
		t.Fatal("missing real handshake or traffic statistics")
	}
}
