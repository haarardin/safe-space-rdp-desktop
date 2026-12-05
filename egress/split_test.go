package main

import (
 "context"
 "errors"
 "net"
 "net/netip"
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
)

func TestSplitRoutesAndNoFallback(t *testing.T) {
 prefixes,e:=parseVPNPrefixes("8.8.8.0/24 1.1.1.1/32")
 if e!=nil {t.Fatal(e)}
 unavailable:=errors.New("VPN unavailable")
 var calls []string
 dial:=splitDial(splitPolicy{vpnPrefixes:prefixes},func(_ context.Context,n,a string)(net.Conn,error){calls=append(calls,"direct:"+a);return nil,nil},func(_ context.Context,n,a string)(net.Conn,error){calls=append(calls,"vpn:"+a);return nil,unavailable})
 if _,e=dial(context.Background(),"tcp","8.8.8.8:443");!errors.Is(e,unavailable){t.Fatal(e)}
 if _,e=dial(context.Background(),"tcp","1.1.1.1:53");!errors.Is(e,unavailable){t.Fatal(e)}
 if _,e=dial(context.Background(),"tcp","9.9.9.9:443");e!=nil{t.Fatal(e)}
 if _,e=dial(context.Background(),"tcp","example.com:443");!errors.Is(e,denied){t.Fatal(e)}
 if got:=strings.Join(calls," ");got!="vpn:8.8.8.8:443 vpn:1.1.1.1:53 direct:9.9.9.9:443"{t.Fatal(got)}
}

func TestSplitCIDRValidation(t *testing.T){
 for _,raw:=range []string{"","8.8.8.8","8.8.8.8/24","::/0","0.0.0.0/0","nonsense"} {
  if _,e:=parseVPNPrefixes(raw);e==nil{t.Fatalf("accepted %q",raw)}
 }
}

func TestSplitDNSMixedAnswersAndDenial(t *testing.T){
 prefixes,_:=parseVPNPrefixes("8.8.8.0/24 192.168.0.0/16")
 p:=&policy{splitPolicy:splitPolicy{vpnPrefixes:prefixes},blocked:[]netip.Prefix{netip.MustParsePrefix("192.168.0.0/16")}}
 p.resolve=func(_ context.Context,_,h string)([]netip.Addr,error){
  if h=="denied.example." {return []netip.Addr{netip.MustParseAddr("8.8.8.8"),netip.MustParseAddr("192.168.1.1")},nil}
  return []netip.Addr{netip.MustParseAddr("9.9.9.9"),netip.MustParseAddr("8.8.8.8")},nil
 }
 if a,e:=p.target(context.Background(),"mixed.example:443");e!=nil||a!="8.8.8.8:443"{t.Fatalf("%s %v",a,e)}
 if _,e:=p.target(context.Background(),"denied.example:443");!errors.Is(e,denied){t.Fatal(e)}
 if e:=validateSplitProbe(p,"8.8.8.8:443",true);e!=nil{t.Fatal(e)}
 if e:=validateSplitProbe(p,"9.9.9.9:443",false);e!=nil{t.Fatal(e)}
 if e:=validateSplitProbe(p,"192.168.1.1:443",true);e==nil{t.Fatal("private probe allowed")}
 if e:=validateSplitProbe(p,"9.9.9.9:443",true);e==nil{t.Fatal("wrong route accepted")}
}

func TestSplitHTTPConnectNeverFallsBack(t *testing.T) {
 prefixes,_:=parseVPNPrefixes("8.8.8.0/24")
 p:=&policy{splitPolicy:splitPolicy{vpnPrefixes:prefixes},blocked:[]netip.Prefix{netip.MustParsePrefix("192.168.0.0/16")}}
 p.resolve=func(context.Context,string,string)([]netip.Addr,error){
  return []netip.Addr{netip.MustParseAddr("9.9.9.9"),netip.MustParseAddr("8.8.8.8")},nil
 }
 vpnCalls:=0
 p.dial=splitDial(splitPolicy{vpnPrefixes:prefixes},func(context.Context,string,string)(net.Conn,error){t.Fatal("protected target leaked to direct dialer");return nil,denied},func(_ context.Context,_,a string)(net.Conn,error){vpnCalls++;if a!="8.8.8.8:443"{t.Fatal(a)};return nil,errors.New("upstream unavailable")})
 h:=handler(p,netip.MustParsePrefix("10.253.87.0/24"))
 r:=httptest.NewRequest(http.MethodConnect,"mixed.example:443",nil);r.RemoteAddr="10.253.87.20:1234"
 w:=httptest.NewRecorder();h.ServeHTTP(w,r)
 if w.Code!=502||vpnCalls!=1{t.Fatalf("status=%d VPN calls=%d",w.Code,vpnCalls)}
}

func TestDirectExceptionsAndDefaultVPN(t *testing.T) {
 p,e:=parseSplitPolicy("","1.1.1.1/32 8.8.4.0/24")
 if e!=nil {t.Fatal(e)}
 for _,a:=range []string{"1.1.1.1","8.8.4.4"} {
  if p.usesVPN(netip.MustParseAddr(a)){t.Fatal("expected direct",a)}
 }
 for _,a:=range []string{"8.8.8.8","9.9.9.9"} {
  if !p.usesVPN(netip.MustParseAddr(a)){t.Fatal("expected VPN",a)}
 }
 var calls []string
 failure:=errors.New("VPN unavailable")
 dial:=splitDial(p,func(_ context.Context,_,a string)(net.Conn,error){calls=append(calls,"direct:"+a);return nil,nil},func(_ context.Context,_,a string)(net.Conn,error){calls=append(calls,"vpn:"+a);return nil,failure})
 if _,e=dial(context.Background(),"tcp","8.8.8.8:443");!errors.Is(e,failure){t.Fatal(e)}
 if _,e=dial(context.Background(),"tcp","1.1.1.1:53");e!=nil{t.Fatal(e)}
 if got:=strings.Join(calls," ");got!="vpn:8.8.8.8:443 direct:1.1.1.1:53"{t.Fatal(got)}
}
func TestDirectExceptionsMixedAnswers(t *testing.T) {
 sp,_:=parseSplitPolicy("","1.1.1.1/32 192.168.0.0/16")
 p:=&policy{splitPolicy:sp,blocked:[]netip.Prefix{netip.MustParsePrefix("192.168.0.0/16")}}
 p.resolve=func(_ context.Context,_,h string)([]netip.Addr,error){
  if h=="denied.example." {return []netip.Addr{netip.MustParseAddr("1.1.1.1"),netip.MustParseAddr("192.168.1.1")},nil}
  return []netip.Addr{netip.MustParseAddr("1.1.1.1"),netip.MustParseAddr("8.8.8.8")},nil
 }
 if a,e:=p.target(context.Background(),"mixed.example:443");e!=nil||a!="8.8.8.8:443"{t.Fatalf("%s %v",a,e)}
 if _,e:=p.target(context.Background(),"denied.example:443");!errors.Is(e,denied){t.Fatal(e)}
 if e:=validateSplitProbe(p,"1.1.1.1:443",false);e!=nil{t.Fatal(e)}
 if e:=validateSplitProbe(p,"8.8.8.8:443",true);e!=nil{t.Fatal(e)}
 if e:=validateSplitProbe(p,"192.168.1.1:443",false);e==nil{t.Fatal("private exception allowed")}
}
func TestSplitPolicyRejectsAmbiguousLists(t *testing.T) {
 for _,tc:=range [][2]string{{"",""},{"8.8.8.8/32","1.1.1.1/32"},{"","0.0.0.0/0"},{"","1.1.1.1/24"},{"","::/0"}} {
  if _,e:=parseSplitPolicy(tc[0],tc[1]);e==nil{t.Fatalf("accepted %q %q",tc[0],tc[1])}
 }
}
