package main

import (
	"bufio"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"
)

const maxProfileSize = 1 << 20

type rawProfile struct {
	iface map[string]string
	peers []map[string]string
}

type field struct {
	name, value string
}

type peerConfig struct {
	key      string
	endpoint string
	fields   []field
}

type profile struct {
	addresses []netip.Addr
	dns       []netip.Addr
	mtu       int
	fields    []field
	peers     []peerConfig
}

// The keys correspond to the pinned official AWG v3 UAPI. wg-quick
// host settings are intentionally not executed by this userspace adapter.
var deviceFields = []struct{ ini, uapi string }{
	{"jc", "jc"}, {"jmin", "jmin"}, {"jmax", "jmax"},
	{"s1", "s1"}, {"s2", "s2"}, {"s3", "s3"}, {"s4", "s4"},
	{"h1", "h1"}, {"h2", "h2"}, {"h3", "h3"}, {"h4", "h4"},
	{"i1", "i1"}, {"i2", "i2"}, {"i3", "i3"}, {"i4", "i4"}, {"i5", "i5"},
	{"contentpaddingaddition", "content_padding_addition"},
	{"rekeyaftertime", "rekey_after_time"}, {"rekeytimeout", "rekey_timeout"},
	{"rejectaftertime", "reject_after_time"}, {"keepalivetimeout", "keepalive_timeout"},
	{"maxhandshakeattempts", "max_handshake_attempts"},
	{"listenport", "listen_port"},
}

func knownKey(key string, peer bool) bool {
	if peer {
		switch key {
		case "publickey", "presharedkey", "endpoint", "allowedips", "persistentkeepalive":
			return true
		}
		return false
	}
	switch key {
	case "privatekey", "address", "dns", "mtu", "headerprotectionkey", "randomtrailers", "disablecookies",
		"table", "preup", "postup", "predown", "postdown", "saveconfig", "fwmark":
		return true
	}
	for _, f := range deviceFields {
		if f.ini == key {
			return true
		}
	}
	return false
}

func parseINI(r io.Reader) (rawProfile, error) {
	raw := rawProfile{iface: make(map[string]string)}
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), maxProfileSize)
	var current map[string]string
	var isPeer, seenInterface bool
	for n := 1; s.Scan(); n++ {
		line := strings.TrimSpace(s.Text())
		if i := strings.IndexAny(line, "#;"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		switch strings.ToLower(line) {
		case "[interface]":
			if seenInterface || len(raw.peers) != 0 {
				return raw, fmt.Errorf("line %d: duplicate or misplaced Interface", n)
			}
			seenInterface = true
			current, isPeer = raw.iface, false
			continue
		case "[peer]":
			if !seenInterface || len(raw.peers) >= 32 {
				return raw, fmt.Errorf("line %d: missing Interface or too many peers", n)
			}
			current, isPeer = make(map[string]string), true
			raw.peers = append(raw.peers, current)
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if current == nil || !ok {
			return raw, fmt.Errorf("line %d: invalid configuration syntax", n)
		}
		key := strings.ToLower(strings.TrimSpace(name))
		key = strings.NewReplacer("_", "", "-", "").Replace(key)
		value = strings.TrimSpace(value)
		if !knownKey(key, isPeer) {
			return raw, fmt.Errorf("line %d: unsupported configuration field", n)
		}
		if strings.ContainsAny(value, "\r\n\x00") || value == "" {
			return raw, fmt.Errorf("line %d: empty or invalid field", n)
		}
		if old, exists := current[key]; exists {
			switch key {
			case "address", "dns", "allowedips":
				value = old + "," + value
			case "preup", "postup", "predown", "postdown":
				// Ignored; never execute host hooks.
			default:
				return raw, fmt.Errorf("line %d: duplicate field", n)
			}
		}
		current[key] = value
	}
	if s.Err() != nil {
		return raw, fmt.Errorf("invalid or oversized configuration")
	}
	if !seenInterface || len(raw.peers) == 0 {
		return raw, fmt.Errorf("Interface and at least one Peer are required")
	}
	return raw, nil
}

func decodeKey(s string) (string, error) {
	var b []byte
	var err error
	if len(s) == 64 {
		b, err = hex.DecodeString(s)
	} else {
		b, err = base64.StdEncoding.Strict().DecodeString(s)
	}
	if err != nil || len(b) != 32 {
		return "", fmt.Errorf("expected a 32-byte key")
	}
	return hex.EncodeToString(b), nil
}

func splitValues(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func parseProfile(r io.Reader) (profile, error) {
	raw, err := parseINI(r)
	cfg := profile{mtu: 1420}
	if err != nil {
		return cfg, err
	}
	key, err := decodeKey(raw.iface["privatekey"])
	if err != nil {
		return cfg, fmt.Errorf("Interface.PrivateKey: %w", err)
	}
	cfg.fields = append(cfg.fields, field{"private_key", key})
	for _, f := range deviceFields {
		if value, ok := raw.iface[f.ini]; ok {
			cfg.fields = append(cfg.fields, field{f.uapi, value})
		}
	}
	if value, ok := raw.iface["headerprotectionkey"]; ok {
		key, err := decodeKey(value)
		if err != nil {
			return cfg, fmt.Errorf("Interface.HeaderProtectionKey: %w", err)
		}
		cfg.fields = append(cfg.fields, field{"header_protection_key", key})
	}
	for _, f := range []struct{ ini, uapi string }{
		{"randomtrailers", "random_trailers"}, {"disablecookies", "disable_cookies"},
	} {
		if value, ok := raw.iface[f.ini]; ok {
			switch strings.ToLower(value) {
			case "on", "yes", "true", "1":
				value = "true"
			case "off", "no", "false", "0":
				value = "false"
			default:
				return cfg, fmt.Errorf("invalid boolean field %s", f.ini)
			}
			cfg.fields = append(cfg.fields, field{f.uapi, value})
		}
	}
	ipv4 := false
	for _, value := range splitValues(raw.iface["address"]) {
		ip, err := netip.ParseAddr(value)
		if p, e := netip.ParsePrefix(value); e == nil {
			ip, err = p.Addr(), nil
		}
		if err != nil || ip.IsUnspecified() || ip.IsMulticast() || ip.Zone() != "" || ip.Is4In6() {
			return cfg, fmt.Errorf("invalid Interface.Address")
		}
		ipv4 = ipv4 || ip.Is4()
		cfg.addresses = append(cfg.addresses, ip)
	}
	if !ipv4 {
		return cfg, fmt.Errorf("Interface.Address requires an IPv4 tunnel address")
	}
	for _, value := range splitValues(raw.iface["dns"]) {
		ip, err := netip.ParseAddr(value)
		if err != nil || ip.Zone() != "" || ip.IsUnspecified() {
			return cfg, fmt.Errorf("Interface.DNS must contain numeric addresses")
		}
		cfg.dns = append(cfg.dns, ip)
	}
	if value, ok := raw.iface["mtu"]; ok {
		mtu, err := strconv.Atoi(value)
		if err != nil || mtu < 576 || mtu > 9000 {
			return cfg, fmt.Errorf("invalid Interface.MTU (expected 576..9000)")
		}
		cfg.mtu = mtu
	}
	keys := make(map[string]bool)
	for i, rawPeer := range raw.peers {
		p := peerConfig{endpoint: rawPeer["endpoint"]}
		p.key, err = decodeKey(rawPeer["publickey"])
		if err != nil || keys[p.key] {
			return cfg, fmt.Errorf("Peer[%d]: invalid or duplicate PublicKey", i+1)
		}
		keys[p.key] = true
		if _, _, err := endpointParts(p.endpoint); err != nil {
			return cfg, fmt.Errorf("Peer[%d]: invalid Endpoint", i+1)
		}
		if value, ok := rawPeer["presharedkey"]; ok {
			key, err := decodeKey(value)
			if err != nil {
				return cfg, fmt.Errorf("Peer[%d]: invalid PresharedKey", i+1)
			}
			p.fields = append(p.fields, field{"preshared_key", key})
		}
		allowed := splitValues(rawPeer["allowedips"])
		if len(allowed) == 0 {
			return cfg, fmt.Errorf("Peer[%d]: missing AllowedIPs", i+1)
		}
		for _, value := range allowed {
			prefix, err := netip.ParsePrefix(value)
			if err != nil {
				return cfg, fmt.Errorf("Peer[%d]: invalid AllowedIPs", i+1)
			}
			p.fields = append(p.fields, field{"allowed_ip", prefix.Masked().String()})
		}
		if value, ok := rawPeer["persistentkeepalive"]; ok {
			if strings.EqualFold(value, "off") {
				value = "0"
			}
			p.fields = append(p.fields, field{"persistent_keepalive_interval", value})
		}
		cfg.peers = append(cfg.peers, p)
	}
	return cfg, nil
}

// No original hostnames, hooks or DNS configuration are passed to UAPI.
func (cfg profile) ipc(endpoints []netip.AddrPort) (string, error) {
	if len(endpoints) != len(cfg.peers) {
		return "", fmt.Errorf("missing resolved Endpoints")
	}
	var b strings.Builder
	write := func(f field) {
		b.WriteString(f.name + "=" + f.value + "\n")
	}
	for _, f := range cfg.fields {
		write(f)
	}
	write(field{"replace_peers", "true"})
	for i, p := range cfg.peers {
		if !endpoints[i].IsValid() || endpoints[i].Port() == 0 {
			return "", fmt.Errorf("invalid resolved Endpoint")
		}
		write(field{"public_key", p.key})
		write(field{"endpoint", endpoints[i].String()})
		write(field{"replace_allowed_ips", "true"})
		for _, f := range p.fields {
			write(f)
		}
	}
	return b.String(), nil
}
