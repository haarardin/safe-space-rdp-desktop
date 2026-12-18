package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func TestPinnedHTTPPoolAndFreshPolicy(t *testing.T) {
	var connections atomic.Int32
	upstream:=httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		fmt.Fprint(w,r.Host)
	}))
	upstream.Config.ConnState=func(_ net.Conn, state http.ConnState){if state==http.StateNew{connections.Add(1)}}
	upstream.Start()
	defer upstream.Close()
	options:=defaultProxyOptions()
	options.keepAlive=time.Second
	var changed, deniedAnswer bool
	p:=&policy{blocked:[]netip.Prefix{netip.MustParsePrefix("192.168.0.0/16")}}
	p.resolve=func(context.Context,string,string)([]netip.Addr,error){
		if deniedAnswer{return []netip.Addr{netip.MustParseAddr("192.168.1.1")},nil}
		if changed{return []netip.Addr{netip.MustParseAddr("8.8.4.4")},nil}
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")},nil
	}
	var dialed []string
	p.dial=func(ctx context.Context,_ string,address string)(net.Conn,error){
		dialed=append(dialed,address)
		return (&net.Dialer{}).DialContext(ctx,"tcp4",upstream.Listener.Addr().String())
	}
	h:=handlerWithOptions(p,netip.MustParsePrefix("127.0.0.0/8"),options,&proxyStats{})
	// Call handler directly so the test observes exactly the transport pool.
	request:=func(authority string,want int) {
		t.Helper()
		r:=httptest.NewRequest(http.MethodGet,"http://"+authority+"/",nil)
		r.RemoteAddr="127.0.0.1:1234"
		w:=httptest.NewRecorder()
		h.ServeHTTP(w,r)
		res:=w.Result();defer res.Body.Close()
		body,_:=io.ReadAll(res.Body)
		if res.StatusCode!=want || (want==200&&string(body)!=authority){t.Fatalf("got %d %q",res.StatusCode,body)}
	}
	request("one.example",200)
	request("one.example",200)
	if connections.Load()!=1{t.Fatalf("same IP and authority not reused: %d",connections.Load())}
	request("two.example",200)
	if connections.Load()!=2{t.Fatal("different authorities shared pool")}
	changed=true
	request("one.example",200)
	if connections.Load()!=3||len(dialed)!=3||dialed[2]!="8.8.4.4:80"{t.Fatal("DNS change not pinned to new IP")}
	deniedAnswer=true
	request("one.example",403)
	if connections.Load()!=3{t.Fatal("denied fresh DNS answer reused a connection")}
}

func TestProxyOptionValidation(t *testing.T) {
	t.Setenv("PROXY_MAX_CONNECTIONS","0")
	if _,err:=proxyOptionsFromEnv();err==nil{t.Fatal("accepted zero connection limit")}
	t.Setenv("PROXY_MAX_CONNECTIONS","64")
	t.Setenv("PROXY_IDLE_TIMEOUT","-1s")
	if _,err:=proxyOptionsFromEnv();err==nil{t.Fatal("accepted negative timeout")}
	t.Setenv("PROXY_IDLE_TIMEOUT","30s")
	if o,err:=proxyOptionsFromEnv();err!=nil||o.maxConnections!=64||o.idleTimeout!=30*time.Second{t.Fatalf("invalid options: %+v %v",o,err)}
}
