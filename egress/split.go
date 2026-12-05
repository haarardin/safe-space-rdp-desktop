package main

import (
 "context"
 "fmt"
 "net"
 "net/netip"
 "strings"
)

func matchesPrefix(prefixes []netip.Prefix, ip netip.Addr) bool {
 for _, prefix := range prefixes {
  if prefix.Contains(ip) { return true }
 }
 return false
}

func parseVPNPrefixes(raw string) ([]netip.Prefix,error) {
 var prefixes []netip.Prefix
 for _, token := range strings.Fields(raw) {
  prefix, err := netip.ParsePrefix(token)
  if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() || prefix.Bits() == 0 {
   return nil, fmt.Errorf("invalid split IPv4 CIDR %q; use canonical CIDRs, /32 for a single IP, vpn mode for /0",token)
  }
  prefixes=append(prefixes,prefix)
 }
 if len(prefixes)==0 { return nil,fmt.Errorf("split mode requires nonempty VPN_SPLIT_CIDRS") }
 return prefixes,nil
}

// Exactly one nonempty list in split mode. With neither, the host
// selects full VPN with no direct uplink.
type splitPolicy struct {
 vpnPrefixes []netip.Prefix
 directPrefixes []netip.Prefix
}
func parseSplitPolicy(vpnRaw,directRaw string)(splitPolicy,error) {
 var p splitPolicy
 vpnSet,directSet:=strings.TrimSpace(vpnRaw)!="",strings.TrimSpace(directRaw)!=""
 if vpnSet==directSet {return p,fmt.Errorf("split mode requires exactly one nonempty VPN_SPLIT_CIDRS or DIRECT_SPLIT_CIDRS")}
 var err error
 if vpnSet {p.vpnPrefixes,err=parseVPNPrefixes(vpnRaw)} else {p.directPrefixes,err=parseVPNPrefixes(directRaw)}
 return p,err
}
func (p splitPolicy) usesVPN(ip netip.Addr) bool {
 if len(p.directPrefixes)>0 {return !matchesPrefix(p.directPrefixes,ip)}
 return matchesPrefix(p.vpnPrefixes,ip)
}

// Select once, based exclusively on the vetted numeric IPv4 address.
// There is deliberately no retry using the other dialer.
func splitDial(policy splitPolicy,direct,vpn dialFunc) dialFunc {
 return func(ctx context.Context,_ string,address string)(net.Conn,error) {
  target,err:=netip.ParseAddrPort(address)
  if err!=nil || !target.Addr().Is4() || target.Port()==0 {return nil,denied}
  if policy.usesVPN(target.Addr()) {return vpn(ctx,"tcp4",address)}
  return direct(ctx,"tcp4",address)
 }
}

func validateSplitProbe(p *policy, raw string, wantVPN bool) error {
 target,err:=netip.ParseAddrPort(raw)
 if err!=nil || target.Port()==0 || !p.allowed(target.Addr()) {
  return fmt.Errorf("expected a permitted public IPv4:port")
 }
 if p.usesVPN(target.Addr())!=wantVPN {
  return fmt.Errorf("probe address does not match expected split route")
 }
 return nil
}
