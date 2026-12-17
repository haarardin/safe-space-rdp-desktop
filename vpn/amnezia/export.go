package main

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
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
	data = bytes.TrimSpace(data)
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
		DNS1 string
		DNS2 string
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
			MTU    string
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
		ini := strings.NewReplacer("$PRIMARY_DNS", wire.DNS1, "$SECONDARY_DNS", wire.DNS2).Replace(last.Config)
		if last.MTU != "" {
			raw, err := parseINI(strings.NewReader(ini))
			if err != nil {
				return "", err
			}
			if raw.iface["mtu"] == "" {
				lines := strings.Split(ini, "\n")
				for i, line := range lines {
					if strings.EqualFold(strings.TrimSpace(line), "[Interface]") {
						lines[i] += "\nMTU = " + last.MTU
						break
					}
				}
				ini = strings.Join(lines, "\n")
			}
		}
		return ini, nil
	}
	return "", fmt.Errorf("vpn:// export has no AmneziaWG container")
}
