package main

import (
 "context"
 "errors"
 "net"
 "io"
 "bytes"
 "net/http"
 "net/http/httptest"
 "time"
 "net/netip"
 "strings"
 "testing"
)
func TestPolicy(t *testing.T){
 p:=&policy{}
 for _,s:=range strings.Fields(reserved){p.blocked=append(p.blocked,netip.MustParsePrefix(s))}
 p.resolve=func(_ context.Context,_,h string)([]netip.Addr,error){
  if h=="mixed.example."{return []netip.Addr{netip.MustParseAddr("1.1.1.1"),netip.MustParseAddr("192.168.1.1")},nil}
  return []netip.Addr{netip.MustParseAddr("8.8.8.8")},nil
 }
 for _,v:=range []string{"127.0.0.1:80","192.168.1.1:443","169.254.169.254:80","[::1]:80","[::ffff:8.8.8.8]:443","mixed.example:443","localhost:80","1.1.1.1:0"}{
  if _,e:=p.target(context.Background(),v);!errors.Is(e,denied){t.Fatalf("%s: %v",v,e)}
 }
 p.dial=func(_ context.Context,network,address string)(net.Conn,error){
  if address!="8.8.8.8:443"||network!="tcp4"{t.Fatalf("unvetted dial %s %s",network,address)}
  return nil,nil
 }
 if _,e:=p.connect(context.Background(),"tcp","public.example:443");e!=nil{t.Fatal(e)}
}
func TestVPNFailureNoFallback(t *testing.T){
 l,e:=net.Listen("tcp4","127.0.0.1:0");if e!=nil{t.Fatal(e)}
 addr:=l.Addr().String();l.Close()
 if c,e:=socksDial(addr)(context.Background(),"tcp4","1.1.1.1:443");e==nil{c.Close();t.Fatal("unexpected success")}
}

func TestSOCKSNumericConnect(t *testing.T) {
 l,e:=net.Listen("tcp4","127.0.0.1:0");if e!=nil{t.Fatal(e)};defer l.Close()
 result:=make(chan error,1)
 go func(){
  c,e:=l.Accept();if e!=nil{result<-e;return};defer c.Close()
  c.SetDeadline(time.Now().Add(5*time.Second))
  greeting:=make([]byte,3);if _,e=io.ReadFull(c,greeting);e!=nil{result<-e;return}
  if !bytes.Equal(greeting,[]byte{5,1,0}){result<-errors.New("bad greeting");return}
  if e=writeAll(c,[]byte{5,0});e!=nil{result<-e;return}
  req:=make([]byte,10);if _,e=io.ReadFull(c,req);e!=nil{result<-e;return}
  if !bytes.Equal(req,[]byte{5,1,0,1,8,8,4,4,1,187}){result<-errors.New("not numeric IPv4 CONNECT to 8.8.4.4:443");return}
  result<-writeAll(c,[]byte{5,0,0,1,0,0,0,0,0,0})
 }()
 c,e:=socksDial(l.Addr().String())(context.Background(),"tcp4","8.8.4.4:443");if e!=nil{t.Fatal(e)};c.Close()
 if e=<-result;e!=nil{t.Fatal(e)}
}
func TestHTTPDenial(t *testing.T){
 p:=&policy{blocked:[]netip.Prefix{netip.MustParsePrefix("192.168.0.0/16")}}
 p.dial=func(context.Context,string,string)(net.Conn,error){t.Fatal("denied destination dialed");return nil,denied}
 h:=handler(p,netip.MustParsePrefix("10.253.87.0/24"))
 for _,tc:=range []struct{method,url string}{
  {"GET","http://192.168.1.1/"},{"CONNECT","192.168.1.1:443"},
 }{
  r:=httptest.NewRequest(tc.method,tc.url,nil);r.RemoteAddr="10.253.87.20:1234"
  w:=httptest.NewRecorder();h.ServeHTTP(w,r);if w.Code!=http.StatusForbidden{t.Fatalf("%s: %d",tc.method,w.Code)}
 }
}
