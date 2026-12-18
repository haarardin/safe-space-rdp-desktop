package main

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// A share export is vpn:// followed by base64url(qCompress(JSON)).
func readProfile(path string) (profile, error) {
	file, err := os.Open(path)
	if err != nil {
		return profile{}, fmt.Errorf("cannot open mounted VPN profile")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxProfileSize+1))
	if err != nil || len(data) > maxProfileSize {
		return profile{}, fmt.Errorf("unreadable or oversized VPN profile")
	}
	return decodeProfile(data)
}

func decodeProfile(data []byte) (profile, error) {
	data = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(data), []byte("\uFEFF")))
	if bytes.HasPrefix(data, []byte("vpn://")) {
		ini, err := decodeExport(string(data[len("vpn://"):]))
		if err != nil {
			return profile{}, err
		}
		data = []byte(ini)
	}
	return parseProfile(bytes.NewReader(data))
}

func decodeExport(payload string) (string, error) {
	compressed, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(payload, "="))
	if err != nil || len(compressed) < 4 {
		return "", fmt.Errorf("invalid vpn:// payload")
	}
	size := binary.BigEndian.Uint32(compressed[:4])
	if size == 0 || size > maxProfileSize {
		return "", fmt.Errorf("invalid or oversized vpn:// export")
	}
	zr, err := zlib.NewReader(bytes.NewReader(compressed[4:]))
	if err != nil {
		return "", fmt.Errorf("invalid vpn:// compressed payload")
	}
	defer zr.Close()
	data, err := io.ReadAll(io.LimitReader(zr, int64(size)+1))
	if err != nil || len(data) != int(size) {
		return "", fmt.Errorf("invalid vpn:// decompressed size")
	}
	// last_config is snake_case in the export; use explicit tags below.
	var wire struct {
		DNS1       string
		DNS2       string
		Containers []struct {
			AWG *struct {
				LastConfig string `json:"last_config"`
			}
		}
	}
	if json.Unmarshal(data, &wire) != nil {
		return "", fmt.Errorf("invalid vpn:// JSON")
	}
	for _, c := range wire.Containers {
		if c.AWG == nil {
			continue
		}
		var last struct {
			Config string
			MTU    json.RawMessage
		}
		if json.Unmarshal([]byte(c.AWG.LastConfig), &last) != nil || last.Config == "" {
			return "", fmt.Errorf("invalid vpn:// AmneziaWG config")
		}
		if wire.DNS1 == "" {
			wire.DNS1 = "1.1.1.1"
		}
		if wire.DNS2 == "" {
			wire.DNS2 = "1.0.0.1"
		}
		ini := last.Config
		for _, replacement := range []struct{ placeholder, value string }{
			{"$PRIMARY_DNS", wire.DNS1}, {"$SECONDARY_DNS", wire.DNS2},
		} {
			if !strings.Contains(ini, replacement.placeholder) {
				continue
			}
			ip, err := netip.ParseAddr(strings.TrimSpace(replacement.value))
			if err != nil || ip.IsUnspecified() || ip.Zone() != "" {
				return "", fmt.Errorf("invalid vpn:// DNS placeholder value")
			}
			ini = strings.ReplaceAll(ini, replacement.placeholder, ip.String())
		}
		if len(last.MTU) != 0 && string(last.MTU) != "null" {
			raw, err := parseINI(strings.NewReader(ini))
			if err != nil {
				return "", err
			}
			if raw.iface["mtu"] == "" {
				// Exports can represent MTU as a numeric JSON value
				// or a quoted string. Never inject arbitrary text.
				mtuText := string(last.MTU)
				if last.MTU[0] == '"' && json.Unmarshal(last.MTU, &mtuText) != nil {
					return "", fmt.Errorf("invalid vpn:// MTU")
				}
				mtuText = strings.TrimSpace(mtuText)
				if mtuText != "" {
					mtu, err := parseMTU(mtuText)
					if err != nil {
						return "", err
					}
					lines := strings.Split(ini, "\n")
					for i, line := range lines {
						if strings.EqualFold(cleanConfigLine(line), "[Interface]") {
							lines[i] += "\nMTU = " + strconv.Itoa(mtu)
							break
						}
					}
					ini = strings.Join(lines, "\n")
				}
			}
		}
		return ini, nil
	}
	return "", fmt.Errorf("vpn:// export has no AmneziaWG container")
}
