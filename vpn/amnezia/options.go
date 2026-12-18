package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

func intEnv(name string, fallback, low, high int) (int, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("invalid %s (expected %d..%d)", name, low, high)
	}
	return n, nil
}

func durationEnv(name string, fallback, low, high time.Duration) (time.Duration, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < low || d > high {
		return 0, fmt.Errorf("invalid %s (expected %s..%s)", name, low, high)
	}
	return d, nil
}

type vpnOptions struct {
	maxConnections int
	connectTimeout, idleTimeout, lifetime time.Duration
}

func defaultVPNOptions() vpnOptions {
	return vpnOptions{384, 20*time.Second, 10*time.Minute, 24*time.Hour}
}

func vpnOptionsFromEnv() (vpnOptions, error) {
	o := defaultVPNOptions()
	var err error
	if o.maxConnections, err = intEnv("VPN_MAX_CONNECTIONS", o.maxConnections, 1, 4096); err != nil {
		return o, err
	}
	for _, spec := range []struct {
		name string
		value *time.Duration
		low, high time.Duration
	}{
		{"VPN_CONNECT_TIMEOUT", &o.connectTimeout, time.Second, time.Minute},
		{"PROXY_IDLE_TIMEOUT", &o.idleTimeout, 10*time.Second, 24*time.Hour},
		{"PROXY_TUNNEL_MAX_LIFETIME", &o.lifetime, time.Minute, 7*24*time.Hour},
	} {
		if *spec.value, err = durationEnv(spec.name, *spec.value, spec.low, spec.high); err != nil {
			return o, err
		}
	}
	return o, nil
}
