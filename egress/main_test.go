package main

import (
 "context"
 "errors"
 "net"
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
