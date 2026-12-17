package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func testINI(endpoint string) string {
	return fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = 10.77.0.2/32, fd00::2/128\nDNS = 8.8.8.8\nJc = 4\nH1 = 123-456\nI1 = <b 0x0102>\nRandomTrailers = on\nPostUp = never executed\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = 0.0.0.0/0, ::/0\nPersistentKeepalive = 25\n", strings.Repeat("11", 32), strings.Repeat("22", 32), endpoint)
}

func TestProfileIPC(t *testing.T) {
	cfg, err := decodeProfile([]byte(testINI("vpn.example.test:12968")))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.addresses) != 2 || cfg.addresses[0].String() != "10.77.0.2" || cfg.mtu != 1420 {
		t.Fatal("unexpected interface settings")
	}
	ipc, err := cfg.ipc([]netip.AddrPort{netip.MustParseAddrPort("192.0.2.10:12968")})
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{
		"endpoint=192.0.2.10:12968", "jc=4", "h1=123-456", "i1=<b 0x0102>",
		"random_trailers=true", "allowed_ip=0.0.0.0/0", "allowed_ip=::/0",
		"persistent_keepalive_interval=25",
	} {
		if !strings.Contains(ipc, wanted+"\n") {
			t.Fatalf("missing field %q", wanted)
		}
	}
	for _, unwanted := range []string{"vpn.example.test", "PostUp", "never executed"} {
		if strings.Contains(ipc, unwanted) {
			t.Fatal("unexpected host-only field in UAPI")
		}
	}
}

func TestExport(t *testing.T) {
	ini := strings.Replace(testINI("vpn.example.test:12345"), "8.8.8.8", "$PRIMARY_DNS", 1)
	last, _ := json.Marshal(map[string]string{"config": ini, "mtu": "1350"})
	data, _ := json.Marshal(map[string]any{
		"dns1": "9.9.9.9", "containers": []any{map[string]any{
			"awg": map[string]string{"last_config": string(last)},
		}},
	})
	var out bytes.Buffer
	binary.Write(&out, binary.BigEndian, uint32(len(data)))
	zw := zlib.NewWriter(&out)
	zw.Write(data)
	zw.Close()
	profile, err := decodeProfile([]byte("vpn://" + base64.RawURLEncoding.EncodeToString(out.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	if profile.mtu != 1350 || len(profile.dns) != 1 || profile.dns[0].String() != "9.9.9.9" {
		t.Fatal("incorrect export metadata")
	}
}

func TestInvalidProfileDoesNotExposeKey(t *testing.T) {
	input := strings.Replace(testINI("vpn.example.test:12968"), strings.Repeat("11", 32), "private-secret-test", 1)
	_, err := decodeProfile([]byte(input))
	if err == nil || strings.Contains(err.Error(), "private-secret-test") {
		t.Fatal("invalid secret accepted or leaked")
	}
	for _, endpoint := range []string{"", "example.test", "example.test:0", "[::1]:51820", "invalid/host:123"} {
		if _, err := decodeProfile([]byte(testINI(endpoint))); err == nil {
			t.Errorf("accepted invalid endpoint %q", endpoint)
		}
	}
}

func TestMultiplePeers(t *testing.T) {
	input := testINI("vpn.example.test:12968") + fmt.Sprintf("[Peer]\nPublicKey=%s\nEndpoint=192.0.2.15:51820\nAllowedIPs=10.12.0.0/16\n", strings.Repeat("33", 32))
	cfg, err := decodeProfile([]byte(input))
	if err != nil || len(cfg.peers) != 2 {
		t.Fatal("multiple peers not parsed", err)
	}
	ipc, err := cfg.ipc([]netip.AddrPort{netip.MustParseAddrPort("192.0.2.10:12968"), netip.MustParseAddrPort("192.0.2.15:51820")})
	if err != nil || strings.Count(ipc, "public_key=") != 2 {
		t.Fatal("multiple peers not rendered", err)
	}
}

func TestResolveEndpoint(t *testing.T) {
	ctx := context.Background()
	calls := 0
	lookup := func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		calls++
		if network != "ip4" || host != "vpn.example.test." {
			t.Fatal("unexpected DNS lookup")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded DNS lookup")
		}
		return []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("192.0.2.11")}, nil
	}
	numeric, err := resolveEndpoint(ctx, "192.0.2.10:12968", lookup)
	if err != nil || calls != 0 || numeric[0].String() != "192.0.2.10:12968" {
		t.Fatal("numeric endpoint used resolver")
	}
	result, err := resolveEndpoint(ctx, "vpn.example.test:12968", lookup)
	if err != nil || calls != 1 || len(result) != 2 || result[1].String() != "192.0.2.11:12968" {
		t.Fatal("DNS lookup did not preserve port and deduplicate")
	}
	if nextEndpoint(result[0], result) != result[1] {
		t.Fatal("failed to choose next endpoint")
	}
	_, err = resolveEndpoint(ctx, "vpn.example.test:12968", func(context.Context, string, string) ([]netip.Addr, error) {
		return nil, errors.New("private-secret-test")
	})
	if err == nil || strings.Contains(err.Error(), "private-secret-test") {
		t.Fatal("resolver failure not sanitized")
	}
}

type fakeDevice struct {
	raw string
	updates []string
}

func (f *fakeDevice) IpcGet() (string, error) { return f.raw, nil }
func (f *fakeDevice) IpcSet(s string) error {
	f.updates = append(f.updates, s)
	return nil
}

func TestRefreshStalePeerOnly(t *testing.T) {
	cfg, err := decodeProfile([]byte(testINI("vpn.example.test:12968")))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	d := &fakeDevice{raw: fmt.Sprintf("private_key=secret\npublic_key=%s\nendpoint=192.0.2.10:12968\nlast_handshake_time_sec=999\nrx_bytes=12\ntx_bytes=34\n", cfg.peers[0].key)}
	calls := 0
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		calls++
		return []netip.Addr{netip.MustParseAddr("192.0.2.11")}, nil
	}
	refreshPeers(context.Background(), d, cfg, lookup, now)
	if calls != 0 || len(d.updates) != 0 {
		t.Fatal("healthy peer was changed")
	}
	d.raw = strings.Replace(d.raw, "time_sec=999", "time_sec=100", 1)
	refreshPeers(context.Background(), d, cfg, lookup, now)
	if calls != 1 || len(d.updates) != 1 || !strings.Contains(d.updates[0], "update_only=true\nendpoint=192.0.2.11:12968\n") ||
		strings.Contains(d.updates[0], "private_key") || strings.Contains(d.updates[0], "allowed_ip") {
		t.Fatal("stale peer not refreshed safely")
	}
}
