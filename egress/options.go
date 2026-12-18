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

type proxyOptions struct {
	maxConnections, maxIdle, maxIdlePerHost int
	connectTimeout, idleTimeout, lifetime, keepAlive, vpnDial time.Duration
}

func defaultProxyOptions() proxyOptions {
	return proxyOptions{256, 64, 8, 30*time.Second, 10*time.Minute, 24*time.Hour, time.Minute, 20*time.Second}
}

func proxyOptionsFromEnv() (proxyOptions, error) {
	o := defaultProxyOptions()
	var err error
	for _, spec := range []struct {
		name string
		value *int
		low, high int
	}{
		{"PROXY_MAX_CONNECTIONS", &o.maxConnections, 1, 4096},
		{"PROXY_MAX_IDLE_CONNECTIONS", &o.maxIdle, 1, 1024},
		{"PROXY_MAX_IDLE_CONNECTIONS_PER_HOST", &o.maxIdlePerHost, 1, 128},
	} {
		if *spec.value, err = intEnv(spec.name, *spec.value, spec.low, spec.high); err != nil {
			return o, err
		}
	}
	for _, spec := range []struct {
		name string
		value *time.Duration
		low, high time.Duration
	}{
		{"PROXY_CONNECT_TIMEOUT", &o.connectTimeout, 5*time.Second, 2*time.Minute},
		{"PROXY_IDLE_TIMEOUT", &o.idleTimeout, 10*time.Second, 24*time.Hour},
		{"PROXY_TUNNEL_MAX_LIFETIME", &o.lifetime, time.Minute, 7*24*time.Hour},
		{"PROXY_KEEPALIVE_TIMEOUT", &o.keepAlive, time.Second, 10*time.Minute},
		{"VPN_CONNECT_TIMEOUT", &o.vpnDial, time.Second, time.Minute},
	} {
		if *spec.value, err = durationEnv(spec.name, *spec.value, spec.low, spec.high); err != nil {
			return o, err
		}
	}
	if o.maxIdlePerHost > o.maxIdle {
		return o, fmt.Errorf("PROXY_MAX_IDLE_CONNECTIONS_PER_HOST exceeds PROXY_MAX_IDLE_CONNECTIONS")
	}
	return o, nil
}
