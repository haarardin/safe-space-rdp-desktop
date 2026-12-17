package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func tcpPair(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP:net.IPv4(127,0,0,1)})
	if err != nil {t.Fatal(err)}
	defer ln.Close()
	a, err := net.DialTCP("tcp4", nil, ln.Addr().(*net.TCPAddr))
	if err != nil {t.Fatal(err)}
	b, err := ln.AcceptTCP()
	if err != nil {a.Close();t.Fatal(err)}
	t.Cleanup(func(){a.Close();b.Close()})
	a.SetDeadline(time.Now().Add(5*time.Second))
	b.SetDeadline(time.Now().Add(5*time.Second))
	return a,b
}
func TestRelayHalfCloseAndLargeBytes(t *testing.T) {
	client, proxyClient:=tcpPair(t)
	proxyUpstream, server:=tcpPair(t)
	stats:=&relayStats{}
	done:=make(chan struct{})
	go func(){
		defer close(done)
		relayTCP(context.Background(),proxyClient,proxyUpstream,proxyClient,2*time.Second,5*time.Second,stats)
	}()
	payload:=bytes.Repeat([]byte("abcd"),128*1024)
	serverErr:=make(chan error,1)
	go func(){
		b,err:=io.ReadAll(server)
		if err==nil {
			_,err=server.Write(b)
		}
		if err==nil {err=server.CloseWrite()}
		serverErr<-err
	}()
	if _,err:=client.Write(payload);err!=nil {t.Fatal(err)}
	if err:=client.CloseWrite();err!=nil {t.Fatal(err)}
	got,err:=io.ReadAll(client)
	if err!=nil||!bytes.Equal(got,payload){t.Fatalf("bad echoed data: size=%d err=%v",len(got),err)}
	if err=<-serverErr;err!=nil{t.Fatal(err)}
	select{case <-done:case <-time.After(5*time.Second):t.Fatal("relay did not finish")}
	if stats.sent.Load()!=uint64(len(payload))||stats.received.Load()!=uint64(len(payload))||stats.active.Load()!=0||stats.errors.Load()!=0{t.Fatal("unexpected relay counters")}
}
func TestRelayIdleAndCancel(t *testing.T) {
	for _, byCancel:=range []bool{false,true} {
		client,a:=tcpPair(t)
		b,server:=tcpPair(t)
		stats:=&relayStats{}
		ctx,cancel:=context.WithCancel(context.Background())
		done:=make(chan struct{})
		go func(){defer close(done);relayTCP(ctx,a,b,a,100*time.Millisecond,5*time.Second,stats)}()
		if byCancel {cancel()}
		select{case <-done:case <-time.After(3*time.Second):t.Fatal("relay did not stop")}
		cancel()
		if !byCancel && stats.idleExpired.Load()!=1 {t.Fatal("idle not recorded")}
		if _,err:=client.Read(make([]byte,1));err==nil{t.Fatal("client still open")}
		if _,err:=server.Read(make([]byte,1));err==nil{t.Fatal("upstream still open")}
	}
}
