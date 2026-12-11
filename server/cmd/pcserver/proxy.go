package main

import (
	"net"
	"net/http"
	"strings"
)

// trustProxy is used only in PCS_TLS_MODE=proxy, where Caddy or nginx on the
// same VPS terminates TLS. Every request then arrives from 127.0.0.1, so the
// rate limits would count all visitors as one. When the peer is loopback, the
// client address is taken from the last X-Forwarded-For entry (the one the
// local proxy appended). Any other peer keeps its own address, so a client
// that reaches the port directly cannot choose its address.
func trustProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err == nil && isLoopback(host) {
			if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
				parts := strings.Split(xff, ",")
				if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
					r.RemoteAddr = net.JoinHostPort(ip, "0")
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
