package main

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

// defaultTrustedProxies is used when PCS_TRUSTED_PROXIES is empty: only a
// proxy on the same machine (Caddy or nginx on the VPS) is believed.
const defaultTrustedProxies = "127.0.0.0/8,::1/128"

// parseTrustedProxies reads PCS_TRUSTED_PROXIES: a comma-separated list of
// CIDRs (or single IPs). An empty value means loopback only.
func parseTrustedProxies(v string) ([]*net.IPNet, error) {
	if strings.TrimSpace(v) == "" {
		v = defaultTrustedProxies
	}
	var nets []*net.IPNet
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			ip := net.ParseIP(part)
			if ip == nil {
				return nil, fmt.Errorf("PCS_TRUSTED_PROXIES: %q is not an IP address or CIDR", part)
			}
			bits := 128
			if ip.To4() != nil {
				bits = 32
			}
			part = fmt.Sprintf("%s/%d", ip, bits)
		}
		_, n, err := net.ParseCIDR(part)
		if err != nil {
			return nil, fmt.Errorf("PCS_TRUSTED_PROXIES: %q is not a valid CIDR", part)
		}
		nets = append(nets, n)
	}
	if len(nets) == 0 {
		return nil, fmt.Errorf("PCS_TRUSTED_PROXIES has no usable entry")
	}
	return nets, nil
}

func inNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// trustProxy is used only in PCS_TLS_MODE=proxy, where a reverse proxy (Caddy,
// nginx, or Traefik in Dokploy) terminates TLS. Every request then arrives from
// the proxy, so the rate limits would count all visitors as one.
//
// When the direct peer is inside trusted, the client address is the right-most
// X-Forwarded-For entry that is not itself a trusted proxy. Each trusted proxy
// appends the address it saw, so walking from the right skips our own proxies
// and stops at the first address that a trusted hop reported; anything further
// left could have been written by the client. A peer outside trusted keeps its
// own address, so a client that reaches the port directly cannot choose it.
func trustProxy(next http.Handler, trusted []*net.IPNet) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if peer := net.ParseIP(host); err == nil && peer != nil && inNets(peer, trusted) {
			var hops []string
			for _, h := range r.Header.Values("X-Forwarded-For") {
				hops = append(hops, strings.Split(h, ",")...)
			}
			for i := len(hops) - 1; i >= 0; i-- {
				ip := net.ParseIP(strings.TrimSpace(hops[i]))
				if ip == nil {
					break // garbage entry: stop, keep the peer's address
				}
				if inNets(ip, trusted) {
					continue
				}
				r.RemoteAddr = net.JoinHostPort(ip.String(), "0")
				break
			}
		}
		next.ServeHTTP(w, r)
	})
}
