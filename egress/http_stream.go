package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

func minTime(a,b time.Time) time.Time {
	if a.Before(b) {return a}
	return b
}

// For ordinary HTTP only. Keep the upstream's inactivity deadline fresh;
// http.Transport owns connection pooling and closes unused idle sockets.
type idleHTTPConn struct {
	net.Conn
	idle time.Duration
}

func (c *idleHTTPConn) Read(p []byte)(int,error) {
	if err:=c.SetReadDeadline(time.Now().Add(c.idle));err!=nil{return 0,err}
	return c.Conn.Read(p)
}
func (c *idleHTTPConn) Write(p []byte)(int,error) {
	if err:=c.SetWriteDeadline(time.Now().Add(c.idle));err!=nil{return 0,err}
	return c.Conn.Write(p)
}

type idleRequestBody struct {
	io.ReadCloser
	controller *http.ResponseController
	deadline func() time.Time
}
func (b *idleRequestBody) Read(p []byte)(int,error) {
	if err:=b.controller.SetReadDeadline(b.deadline());err!=nil&&!errors.Is(err,http.ErrNotSupported){return 0,err}
	return b.ReadCloser.Read(p)
}
type idleResponseWriter struct {
	writer http.ResponseWriter
	controller *http.ResponseController
	deadline func() time.Time
	flush bool
}
func (w *idleResponseWriter) Write(p []byte)(int,error) {
	if err:=w.controller.SetWriteDeadline(w.deadline());err!=nil&&!errors.Is(err,http.ErrNotSupported){return 0,err}
	n,err:=w.writer.Write(p)
	if err==nil&&w.flush {
		err=w.controller.Flush()
		if errors.Is(err,http.ErrNotSupported){err=nil}
	}
	return n,err
}
