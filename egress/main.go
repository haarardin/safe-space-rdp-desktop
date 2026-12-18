package main

import (
 "context"
 "crypto/sha256"
 "fmt"
 "sync/atomic"
 "encoding/binary"
 "errors"
 "io"
 "log"
 "net"
 "net/http"
 "net/netip"
 "os"
 "strconv"
 "strings"
 "time"
)

const reserved = "0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12 192.0.0.0/24 192.0.2.0/24 192.88.99.0/24 192.168.0.0/16 198.18.0.0/15 198.51.100.0/24 203.0.113.0/24 224.0.0.0/3"
var denied = errors.New("destination denied")
type dialFunc func(context.Context, string, string) (net.Conn, error)
type policy struct {
 blocked []netip.Prefix
 resolve func(context.Context, string, string) ([]netip.Addr,error)
 dial dialFunc
 connectTimeout time.Duration
 splitPolicy
}
func (p *policy) allowed(ip netip.Addr) bool {
 if !ip.Is4() || !ip.IsGlobalUnicast() { return false }
 for _, n := range p.blocked { if n.Contains(ip) { return false } }
 return true
}
func (p *policy) target(ctx context.Context, address string) (string,error) {
 host, port, err := net.SplitHostPort(address)
 if err != nil { return "", denied }
 n, err := strconv.Atoi(port)
 if err != nil || n < 1 || n > 65535 { return "", denied }
 var ips []netip.Addr
 if ip, e := netip.ParseAddr(host); e == nil { ips = []netip.Addr{ip} } else {
  if strings.ContainsAny(host, "%/\\@") || !strings.Contains(strings.TrimSuffix(host,"."),".") { return "", denied }
  ips, err = p.resolve(ctx,"ip4",strings.TrimSuffix(host,".")+".")
  if err != nil { return "", err }
 }
 if len(ips)==0 { return "", denied }
 // Reject mixed public/private answers. Dial only the vetted IP, never the hostname.
 for _, ip := range ips { if !p.allowed(ip) { return "", denied } }
 // In split mode prefer a VPN-matched answer if any vetted A record matches.
 // Do not retry a nonmatching IP after a VPN failure.
 for _, ip := range ips {
  if p.usesVPN(ip) { return net.JoinHostPort(ip.String(),strconv.Itoa(n)),nil }
 }
 return net.JoinHostPort(ips[0].String(),strconv.Itoa(n)),nil
}
func (p *policy) connect(ctx context.Context, _ string, address string) (net.Conn,error) {
 timeout:=p.connectTimeout; if timeout==0 {timeout=defaultProxyOptions().connectTimeout}
 ctx,cancel:=context.WithTimeout(ctx,timeout); defer cancel()
 target, err := p.target(ctx,address)
 if err != nil { return nil,err }
 return p.dial(ctx,"tcp4",target)
}
func writeAll(w io.Writer,b []byte) error {
 for len(b)>0 { n,e:=w.Write(b); if e!=nil{return e}; if n==0{return io.ErrShortWrite}; b=b[n:] }
 return nil
}
// Only numeric IPv4 destinations. No hostname resolution by the upstream.
func socksDial(upstream string) dialFunc {
 return socksDialTimeout(upstream, defaultProxyOptions().vpnDial)
}
func socksDialTimeout(upstream string, vpnDial time.Duration) dialFunc {
 return func(ctx context.Context,_ string,address string)(net.Conn,error){
  h,p,e:=net.SplitHostPort(address); if e!=nil{return nil,e}
  ip,e:=netip.ParseAddr(h); if e!=nil||!ip.Is4(){return nil,denied}
  port,e:=strconv.ParseUint(p,10,16); if e!=nil||port==0{return nil,denied}
  d:=net.Dialer{Timeout:10*time.Second,KeepAlive:30*time.Second}
  c,e:=d.DialContext(ctx,"tcp4",upstream); if e!=nil{return nil,e}
  ok:=false; defer func(){if !ok{c.Close()}}()
  stop := context.AfterFunc(ctx, func(){c.Close()}); defer stop()
  deadline:=time.Now().Add(vpnDial+5*time.Second)
  if t,has:=ctx.Deadline();has&&t.Before(deadline){deadline=t}
  if e=c.SetDeadline(deadline);e!=nil{return nil,e}
  if e=writeAll(c,[]byte{5,1,0});e!=nil{return nil,e}
  var reply [2]byte
  if _,e=io.ReadFull(c,reply[:]);e!=nil{return nil,e}
  if reply!=[2]byte{5,0}{return nil,errors.New("SOCKS authentication negotiation failed")}
  a:=ip.As4(); req:=[]byte{5,1,0,1,a[0],a[1],a[2],a[3],0,0}
  binary.BigEndian.PutUint16(req[8:],uint16(port))
  if e=writeAll(c,req);e!=nil{return nil,e}
  var hdr [4]byte
  if _,e=io.ReadFull(c,hdr[:]);e!=nil{return nil,e}
  if hdr[0]!=5||hdr[1]!=0||hdr[2]!=0{return nil,errors.New("SOCKS CONNECT failed")}
  var size int
  switch hdr[3]{case 1:size=4;case 4:size=16;case 3:var l [1]byte;if _,e=io.ReadFull(c,l[:]);e!=nil{return nil,e};size=int(l[0]);default:return nil,errors.New("invalid SOCKS response")}
  if _,e=io.CopyN(io.Discard,c,int64(size+2));e!=nil{return nil,e}
  if e=c.SetDeadline(time.Time{});e!=nil{return nil,e}
  if !stop() && ctx.Err()!=nil{return nil,ctx.Err()}
  ok=true;return c,nil
 }
}
func stripHop(h http.Header){
 for _, v:=range h.Values("Connection"){for _,n:=range strings.Split(v,","){h.Del(strings.TrimSpace(n))}}
 for _,n:=range []string{"Connection","Proxy-Connection","Keep-Alive","Proxy-Authenticate","Proxy-Authorization","TE","Trailer","Transfer-Encoding","Upgrade"}{h.Del(n)}
}
type proxyStats struct {
 relay relayStats
 requests, rejected, dialFailures, httpErrors atomic.Uint64
}

func handler(p *policy,clients netip.Prefix) http.Handler {
 return handlerWithOptions(p,clients,defaultProxyOptions(),&proxyStats{})
}

// Pool ordinary HTTP only. The pool key contains both approved IP and
// original authority; DNS/ACL/split selection is repeated before every
// request. The synthetic authority is strictly internal and never resolved
// or sent as Host. CONNECT tunnels themselves are never pooled.
func pinnedHTTPAuthority(target, authority string) string {
 h, port, _ := net.SplitHostPort(target)
 sum:=sha256.Sum256([]byte(authority))
 return net.JoinHostPort(fmt.Sprintf("%s-%x.%x",h,sum[:16],sum[16:]),port)
}
func pinnedHTTPDial(p *policy, idle time.Duration) dialFunc {
 return func(ctx context.Context, _ string, address string)(net.Conn,error) {
  h, port, e:=net.SplitHostPort(address)
  if e!=nil{return nil,denied}
  ip,_,ok:=strings.Cut(h,"-")
  if !ok{return nil,denied}
  addr,e:=netip.ParseAddr(ip)
  if e!=nil||!addr.Is4()||!p.allowed(addr){return nil,denied}
  c,err:=p.connect(ctx,"tcp4",net.JoinHostPort(addr.String(),port))
  if err!=nil{return nil,err}
  return &idleHTTPConn{Conn:c,idle:idle},nil
 }
}

func handlerWithOptions(p *policy,clients netip.Prefix, options proxyOptions, stats *proxyStats) http.Handler {
 transport:=&http.Transport{Proxy:nil,DialContext:pinnedHTTPDial(p,options.idleTimeout),
  DisableCompression:true,MaxIdleConns:options.maxIdle,MaxIdleConnsPerHost:options.maxIdlePerHost,
  IdleConnTimeout:options.keepAlive,ResponseHeaderTimeout:30*time.Second,MaxResponseHeaderBytes:1<<20}
 slots:=make(chan struct{},options.maxConnections)
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  host,_,e:=net.SplitHostPort(r.RemoteAddr); ip,e2:=netip.ParseAddr(host)
  if e!=nil||e2!=nil||!clients.Contains(ip){http.Error(w,"forbidden client",403);return}
  select {case slots<-struct{}{}:defer func(){<-slots}();default:stats.rejected.Add(1);http.Error(w,"too many requests",503);return}
  stats.requests.Add(1)
  if r.Method==http.MethodConnect {
   c,e:=p.connect(r.Context(),"tcp",r.Host)
   if e!=nil{stats.dialFailures.Add(1);proxyError(w,e);return}
   defer c.Close()
   hijacker,ok:=w.(http.Hijacker);if !ok{http.Error(w,"unsupported",500);return}
   client,buf,e:=hijacker.Hijack();if e!=nil{return};defer client.Close()
   if _,e=buf.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n");e!=nil{return}
   if e=buf.Flush();e!=nil{return}
   relayTCP(r.Context(),client,c,buf.Reader,options.idleTimeout,options.lifetime,&stats.relay)
   return
  }
  if r.URL.Scheme!="http"||r.URL.Host==""||r.URL.User!=nil||r.URL.Opaque!=""{http.Error(w,"absolute HTTP URL required",400);return}
  port:=r.URL.Port()
  if port==""{port="80"}
  // Vet every request even when a pooled connection already exists.
  ctx,cancel:=context.WithTimeout(r.Context(),options.connectTimeout)
  target,e:=p.target(ctx,net.JoinHostPort(r.URL.Hostname(),port))
  cancel()
  if e!=nil{stats.dialFailures.Add(1);proxyError(w,e);return}
  requestCtx,requestCancel:=context.WithTimeout(r.Context(),options.lifetime)
  defer requestCancel()
  controller:=http.NewResponseController(w)
  hard,_:=requestCtx.Deadline()
  // Override the server's absolute request/response deadlines only
  // for accepted HTTP streaming, retaining a bounded inactivity window.
  deadline:=func() time.Time{return minTime(time.Now().Add(options.idleTimeout),hard)}
  out:=r.Clone(requestCtx);out.RequestURI="";out.Host=out.URL.Host
  if out.Body!=nil && out.Body!=http.NoBody {
   out.Body=&idleRequestBody{ReadCloser:out.Body,controller:controller,deadline:deadline}
  }
  out.URL.Host=pinnedHTTPAuthority(target,out.Host)
  stripHop(out.Header)
  // Never reuse connections for connection-oriented authentication.
  if out.Header.Get("Authorization")!="" {out.Close=true}
  resp,e:=transport.RoundTrip(out);if e!=nil{stats.httpErrors.Add(1);proxyError(w,e);return};defer resp.Body.Close()
  stripHop(resp.Header)
  for k,vs:=range resp.Header{for _,v:=range vs{w.Header().Add(k,v)}}
  if e:=controller.SetWriteDeadline(deadline());e!=nil&&!errors.Is(e,http.ErrNotSupported){stats.httpErrors.Add(1);return}
  w.WriteHeader(resp.StatusCode)
  writer:=&idleResponseWriter{writer:w,controller:controller,deadline:deadline,flush:strings.HasPrefix(resp.Header.Get("Content-Type"),"text/event-stream")||resp.ContentLength<0}
  if _,e:=io.Copy(writer,resp.Body);e!=nil{stats.httpErrors.Add(1)}
 })
}
func proxyError(w http.ResponseWriter,e error){if errors.Is(e,denied){http.Error(w,"destination denied",403)}else{http.Error(w,"upstream unavailable",502)}}
func main(){
 options,e:=proxyOptionsFromEnv();if e!=nil{log.Fatal(e)}
 clients,e:=netip.ParsePrefix(os.Getenv("CLIENT_SUBNET"));if e!=nil||!clients.Addr().Is4(){log.Fatal("invalid CLIENT_SUBNET")}
 listen:=os.Getenv("LISTEN");lh,lp,e:=net.SplitHostPort(listen);lip,e2:=netip.ParseAddr(lh);if e!=nil||e2!=nil||!clients.Contains(lip)||lp!="3128"{log.Fatal("invalid LISTEN")}
 p:=&policy{connectTimeout:options.connectTimeout}
 for _,s:=range strings.Fields(reserved+" "+os.Getenv("BLOCK_CIDRS")){n,e:=netip.ParsePrefix(s);if e!=nil||!n.Addr().Is4(){log.Fatal("invalid blocked CIDR: ",s)};p.blocked=append(p.blocked,n)}
 switch os.Getenv("MODE"){
 case "direct":d:=&net.Dialer{Timeout:10*time.Second,KeepAlive:30*time.Second};p.dial=d.DialContext
 case "vpn", "split":
  upstream:=os.Getenv("SOCKS_UPSTREAM");h,port,e:=net.SplitHostPort(upstream);ip,e2:=netip.ParseAddr(h)
  transit,e3:=netip.ParsePrefix(os.Getenv("TRANSIT_SUBNET"))
  if e!=nil||e2!=nil||e3!=nil||!transit.Contains(ip)||port!="1080"{log.Fatal("invalid VPN upstream")}
  p.dial=socksDialTimeout(upstream,options.vpnDial)
  if os.Getenv("MODE") == "split" {
   p.splitPolicy,e = parseSplitPolicy(os.Getenv("VPN_SPLIT_CIDRS"),os.Getenv("DIRECT_SPLIT_CIDRS"))
   if e!=nil {log.Fatal(e)}
   d:=&net.Dialer{Timeout:10*time.Second,KeepAlive:30*time.Second}
   p.dial=splitDial(p.splitPolicy,d.DialContext,p.dial)
   vpnProbe,directProbe:=os.Getenv("VPN_SPLIT_PROBE"),os.Getenv("DIRECT_SPLIT_PROBE")
   if (vpnProbe=="")!=(directProbe=="") {log.Fatal("configure both split probes or neither")}
   if vpnProbe!="" {
    if e=validateSplitProbe(p,vpnProbe,true);e!=nil{log.Fatal("VPN_SPLIT_PROBE: ",e)}
    if e=validateSplitProbe(p,directProbe,false);e!=nil{log.Fatal("DIRECT_SPLIT_PROBE: ",e)}
   }
  }
 default:log.Fatal("invalid MODE")
 }
 dns,e:=netip.ParseAddr(os.Getenv("DNS_IP"));if e!=nil||!p.allowed(dns){log.Fatal("DNS_IP must be a permitted public IPv4")}
 resolver:=&net.Resolver{PreferGo:true,Dial:func(ctx context.Context,_,_ string)(net.Conn,error){
  // TCP DNS uses the very same dialer as application traffic.
  return p.dial(ctx,"tcp4",net.JoinHostPort(dns.String(),"53"))
 }}
 p.resolve=resolver.LookupNetIP
 stats:=&proxyStats{}
 go func(){
  ticker:=time.NewTicker(time.Minute);defer ticker.Stop()
  for range ticker.C {
   log.Printf("egress requests=%d rejected=%d dial_failures=%d http_errors=%d active_tunnels=%d tx_bytes=%d rx_bytes=%d relay_errors=%d idle_expired=%d lifetime_expired=%d",
    stats.requests.Load(),stats.rejected.Load(),stats.dialFailures.Load(),stats.httpErrors.Load(),stats.relay.active.Load(),stats.relay.sent.Load(),stats.relay.received.Load(),stats.relay.errors.Load(),stats.relay.idleExpired.Load(),stats.relay.lifetimeExpired.Load())
  }
 }()
 srv:=&http.Server{Addr:listen,Handler:handlerWithOptions(p,clients,options,stats),ReadHeaderTimeout:10*time.Second,ReadTimeout:2*time.Minute,WriteTimeout:5*time.Minute,IdleTimeout:30*time.Second,MaxHeaderBytes:32768}
 log.Printf("egress mode=%s listen=%s",os.Getenv("MODE"),listen)
 log.Fatal(srv.ListenAndServe())
}
