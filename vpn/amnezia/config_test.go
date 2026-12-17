package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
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

func exportFixture(t *testing.T, ini string, mtu any, dns string) []byte {
	t.Helper()
	last, err := json.Marshal(map[string]any{"config": ini, "mtu": mtu})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{
		"dns1": dns, "containers": []any{map[string]any{
			"awg": map[string]string{"last_config": string(last)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := binary.Write(&out, binary.BigEndian, uint32(len(data))); err != nil {
		t.Fatal(err)
	}
	zw := zlib.NewWriter(&out)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return []byte("vpn://" + base64.RawURLEncoding.EncodeToString(out.Bytes()))
}

func TestExport(t *testing.T) {
	ini := strings.Replace(testINI("vpn.example.test:12345"), "8.8.8.8", "$PRIMARY_DNS", 1)
	ini = strings.Replace(ini, "[Interface]", "[Interface] # exported configuration", 1)
	for _, mtu := range []any{"1350", 1350} {
		p, err := decodeProfile(exportFixture(t, ini, mtu, "9.9.9.9"))
		if err != nil {
			t.Fatal(err)
		}
		if p.mtu != 1350 || len(p.dns) != 1 || p.dns[0].String() != "9.9.9.9" {
			t.Fatal("incorrect export metadata")
		}
	}
	explicit := strings.Replace(ini, "Address =", "MTU = 1280\nAddress =", 1)
	p, err := decodeProfile(exportFixture(t, explicit, 1350, "9.9.9.9"))
	if err != nil || p.mtu != 1280 {
		t.Fatal("export metadata replaced explicit INI MTU", err)
	}
	for _, tc := range []struct{ mtu any; dns string }{
		{"1350\nJc=99", "9.9.9.9"},
		{1350, "9.9.9.9\nJc=99"},
	} {
		if _, err := decodeProfile(exportFixture(t, ini, tc.mtu, tc.dns)); err == nil {
			t.Fatal("accepted invalid export metadata")
		}
	}
}

func TestOptionalBlankFieldsAndBOM(t *testing.T) {
	ini := "\uFEFF" + strings.Replace(testINI("vpn.example.test:12968"), "I1 = <b 0x0102>", "I1 = <b 0x0102>\nI2 =\nI3 = # unused\nMTU =\nSaveConfig = ", 1)
	ini = strings.Replace(ini, "DNS = 8.8.8.8", "DNS = ", 1)
	ini = strings.Replace(ini, "Endpoint =", "PresharedKey = \nEndpoint =", 1)
	cfg, err := decodeProfile([]byte(strings.ReplaceAll(ini, "\n", "\r\n")))
	if err != nil || cfg.mtu != 1420 || len(cfg.dns) != 0 {
		t.Fatal("valid exported profile rejected", err)
	}
	ipc, err := cfg.ipc([]netip.AddrPort{netip.MustParseAddrPort("192.0.2.10:12968")})
	if err != nil || strings.Contains(ipc, "\ni2=") || strings.Contains(ipc, "\npreshared_key=") {
		t.Fatal("blank optional fields were forwarded to UAPI", err)
	}
}

func TestRejectInvalidPeerKeys(t *testing.T) {
	ini := testINI("vpn.example.test:12968")
	privateBytes, _ := hex.DecodeString(strings.Repeat("11", 32))
	private, err := ecdh.X25519().NewPrivateKey(privateBytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"zero private", strings.Repeat("11", 32), strings.Repeat("00", 32)},
		{"zero public", strings.Repeat("22", 32), strings.Repeat("00", 32)},
		{"low-order public", strings.Repeat("22", 32), "01"+strings.Repeat("00", 31)},
		{"self peer", strings.Repeat("22", 32), hex.EncodeToString(private.PublicKey().Bytes())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeProfile([]byte(strings.Replace(ini, tc.old, tc.replacement, 1))); err == nil {
				t.Fatal("unusable AWG key accepted")
			}
		})
	}
}

func TestRejectDuplicateAllowedPrefixAcrossPeers(t *testing.T) {
	ini := testINI("vpn.example.test:12968") + fmt.Sprintf("[Peer]\nPublicKey=%s\nEndpoint=192.0.2.15:51820\nAllowedIPs=10.12.0.1/16\n", strings.Repeat("33", 32))
	ini = strings.Replace(ini, "0.0.0.0/0", "10.12.0.2/16", 1)
	if _, err := decodeProfile([]byte(ini)); err == nil {
		t.Fatal("duplicate masked prefix assigned to different peers")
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
	previous, _ := refreshPeers(context.Background(), d, cfg, lookup, now, nil, 0)
	if calls != 0 || len(d.updates) != 0 {
		t.Fatal("healthy peer was changed")
	}
	refreshPeers(context.Background(), d, cfg, lookup, now.Add(5*time.Minute), previous, 0)
	if calls != 1 || len(d.updates) != 1 || !strings.Contains(d.updates[0], "update_only=true\nendpoint=192.0.2.11:12968\n") ||
		strings.Contains(d.updates[0], "private_key") || strings.Contains(d.updates[0], "allowed_ip") {
		t.Fatal("stale peer not refreshed safely")
	}
}

func TestRefreshRetainsActiveOrRecoveredPeer(t *testing.T) {
	cfg, err := decodeProfile([]byte(testINI("vpn.example.test:12968")))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	initial := fmt.Sprintf("public_key=%s\nendpoint=192.0.2.10:12968\nlast_handshake_time_sec=100\nrx_bytes=12\n", cfg.peers[0].key)
	for _, tc := range []struct{ name, before, during string; wantDNS bool }{
		{"active RX", strings.Replace(initial, "rx_bytes=12", "rx_bytes=13", 1), "", false},
		{"recovered handshake", initial, strings.Replace(initial, "time_sec=100", "time_sec=999", 1), true},
		{"received during lookup", initial, strings.Replace(initial, "rx_bytes=12", "rx_bytes=13", 1), true},
		{"roamed during lookup", initial, strings.Replace(initial, "192.0.2.10", "192.0.2.13", 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeDevice{raw: tc.before}
			calls := 0
			lookup := func(context.Context, string, string) ([]netip.Addr, error) {
				calls++
				if tc.during != "" {
					d.raw = tc.during
				}
				return []netip.Addr{netip.MustParseAddr("192.0.2.11")}, nil
			}
			refreshPeers(context.Background(), d, cfg, lookup, now, parseStatus(initial), 0)
			if (calls > 0) != tc.wantDNS || len(d.updates) != 0 {
				t.Fatal("active or recovered peer was changed")
			}
		})
	}
}

func TestRefreshResumesAfterBudgetExhaustion(t *testing.T) {
	cfg, err := decodeProfile([]byte(testINI("vpn.example.test:12968") + fmt.Sprintf("[Peer]\nPublicKey=%s\nEndpoint=other.example.test:51820\nAllowedIPs=10.12.0.0/16\n", strings.Repeat("33", 32))))
	if err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf("public_key=%s\nendpoint=192.0.2.10:12968\nlast_handshake_time_sec=0\npublic_key=%s\nendpoint=192.0.2.20:51820\nlast_handshake_time_sec=0\n", cfg.peers[0].key, cfg.peers[1].key)
	d := &fakeDevice{raw: raw}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hosts []string
	previous, next := refreshPeers(ctx, d, cfg, func(context.Context, string, string) ([]netip.Addr, error) {
		cancel()
		return nil, context.Canceled
	}, time.Unix(1000, 0), nil, 0)
	if next != 1 {
		t.Fatal("next peer lost when refresh budget expired")
	}
	refreshPeers(context.Background(), d, cfg, func(_ context.Context, _, host string) ([]netip.Addr, error) {
		hosts = append(hosts, host)
		return nil, errors.New("unavailable")
	}, time.Unix(1060, 0), previous, next)
	if len(hosts) != 2 || hosts[0] != "other.example.test." {
		t.Fatal("later peer did not get first chance to refresh")
	}
}

func TestEndpointRotationStableAcrossDNSOrder(t *testing.T) {
	a := netip.MustParseAddrPort("192.0.2.10:51820")
	b := netip.MustParseAddrPort("192.0.2.11:51820")
	c := netip.MustParseAddrPort("192.0.2.12:51820")
	if nextEndpoint(a, []netip.AddrPort{c, a, b}) != b ||
		nextEndpoint(b, []netip.AddrPort{b, a, c}) != c ||
		nextEndpoint(c, []netip.AddrPort{b, c, a}) != a {
		t.Fatal("unstable DNS failover order")
	}
}

func TestMTUOverride(t *testing.T) {
	cfg := profile{mtu: 1280}
	if err := cfg.overrideMTU(""); err != nil || cfg.mtu != 1280 {
		t.Fatal("empty override changed profile")
	}
	if err := cfg.overrideMTU("1100"); err != nil || cfg.mtu != 1100 {
		t.Fatal("MTU override did not apply")
	}
	for _, raw := range []string{"0", "575", "9001", "invalid"} {
		if err := cfg.overrideMTU(raw); err == nil || cfg.mtu != 1100 {
			t.Fatal("invalid override accepted or mutated profile")
		}
	}
}
