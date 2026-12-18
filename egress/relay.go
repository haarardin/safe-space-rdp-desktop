package main

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"time"
)

type relayStats struct {
	active, sent, received, errors, idleExpired, lifetimeExpired atomic.Uint64
}

type progressWriter struct {
	writer io.Writer
	progress func(int)
}

func (w progressWriter) Write(b []byte) (int, error) {
	n, err := w.writer.Write(b)
	if n > 0 {
		w.progress(n)
	}
	return n, err
}

// relayTCP preserves bytes buffered during CONNECT and TCP half-closes.
// The idle timeout is shared across directions; continuous one-way streams
// must remain usable. Close both sockets on errors, cancellation or expiry.
func relayTCP(ctx context.Context, client, upstream net.Conn, fromClient io.Reader, idle, lifetime time.Duration, stats *relayStats) {
	start := time.Now()
	var last atomic.Int64
	stats.active.Add(1)
	defer stats.active.Add(^uint64(0))
	defer client.Close()
	defer upstream.Close()
	hard := start.Add(lifetime)
	if client.SetDeadline(hard) != nil || upstream.SetDeadline(hard) != nil {
		stats.errors.Add(1)
		return
	}
	done := make(chan error, 2)
	copyHalf := func(dst net.Conn, src io.Reader, counter *atomic.Uint64) {
		_, err := io.Copy(progressWriter{dst, func(n int) {
			counter.Add(uint64(n))
			// A slower writer must not overwrite a newer timestamp.
			now := time.Since(start).Nanoseconds()
			for old := last.Load(); now > old && !last.CompareAndSwap(old, now); old = last.Load() {}
		}}, src)
		if err == nil {
			if half, ok := dst.(interface{ CloseWrite() error }); ok {
				err = half.CloseWrite()
			} else {
				// Connections without half-close cannot signal EOF independently.
				err = dst.Close()
				if err == nil {
					err = io.ErrClosedPipe
				}
			}
		}
		done <- err
	}
	go copyHalf(upstream, fromClient, &stats.sent)
	go copyHalf(client, upstream, &stats.received)
	interval := min(idle/4, time.Second)
	if interval <= 0 {
		interval = time.Nanosecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	timer := time.NewTimer(lifetime)
	defer timer.Stop()
	exited := 0
	closing := false
	for exited < 2 {
		if closing {
			<-done
			exited++
			continue
		}
		select {
		case err := <-done:
			exited++
			if err != nil {
				if !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.ErrClosedPipe) && ctx.Err() == nil {
					stats.errors.Add(1)
				}
				closing = true
			}
		case <-ctx.Done():
			closing = true
		case <-ticker.C:
			if time.Since(start)-time.Duration(last.Load()) >= idle {
				stats.idleExpired.Add(1)
				closing = true
			}
		case <-timer.C:
			stats.lifetimeExpired.Add(1)
			closing = true
		}
		if closing {
			client.Close()
			upstream.Close()
		}
	}
}
