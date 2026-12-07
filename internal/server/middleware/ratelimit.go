package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// rateLimiter tracks request rates per IP
type rateLimiter struct {
	mu      sync.Mutex
	clients map[string]*clientLimiter
}

// clientLimiter tracks requests for a single client
type clientLimiter struct {
	tokens     int
	lastRefill time.Time
}

// RateLimitOptions configures NewRateLimiter.
type RateLimitOptions struct {
	// TrustedProxies are the networks of the reverse proxies in front of the
	// server. X-Forwarded-For and X-Real-IP are read only on connections
	// from these networks; see ClientIP.
	TrustedProxies []netip.Prefix
	// OnLimited, when set, is called once for each request rejected with
	// 429 Too Many Requests.
	OnLimited func()
}

// NewRateLimiter creates a rate limiting middleware that allows limit
// requests per minute per client IP (see ClientIP).
func NewRateLimiter(limit int, opts RateLimitOptions) func(http.Handler) http.Handler {
	limiter := &rateLimiter{
		clients: make(map[string]*clientLimiter),
	}

	// Cleanup old clients every minute
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			limiter.cleanup()
		}
	}()

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			clientIP := ClientIP(r, opts.TrustedProxies)

			if !limiter.allow(clientIP, limit) {
				if opts.OnLimited != nil {
					opts.OnLimited()
				}
				w.Header().Set("Retry-After", "60")
				http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// allow checks if a request is allowed
func (rl *rateLimiter) allow(clientIP string, limit int) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()

	client, exists := rl.clients[clientIP]
	if !exists {
		client = &clientLimiter{
			tokens:     limit,
			lastRefill: now,
		}
		rl.clients[clientIP] = client
	}

	// Refill tokens based on time elapsed
	elapsed := now.Sub(client.lastRefill)
	if elapsed >= time.Minute {
		// Full refill
		client.tokens = limit
		client.lastRefill = now
	}

	// Check if request allowed
	if client.tokens > 0 {
		client.tokens--
		return true
	}

	return false
}

// cleanup removes old client entries
func (rl *rateLimiter) cleanup() {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	for ip, client := range rl.clients {
		if now.Sub(client.lastRefill) > 2*time.Minute {
			delete(rl.clients, ip)
		}
	}
}

// ClientIP returns the IP address of the client that sent r, the key the
// rate limiter counts requests under.
//
// The peer is the host part of r.RemoteAddr (r.RemoteAddr as is when it has
// no port). When the peer is not in trusted, ClientIP returns the peer and
// ignores X-Forwarded-For and X-Real-IP, which any caller can set.
//
// When the peer is a trusted proxy, ClientIP reads the X-Forwarded-For
// entries of every header line in order and walks them from right to left,
// skipping trusted proxies: the first address that is not trusted is the
// client, so entries a client prepends itself are never reached. The walk
// stops at an entry that is not an IP address. When it yields no client,
// ClientIP falls back to X-Real-IP if it is an IP address, then to the peer.
//
// Addresses are returned in normal form (IPv4-mapped IPv6 as IPv4, no
// zone), so equivalent forms share one key.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		peer = host
	}
	peerAddr, ok := parseIP(peer)
	if !ok {
		return peer
	}
	if !isTrusted(peerAddr, trusted) {
		return peerAddr.String()
	}

	if client, ok := forwardedClient(r.Header.Values("X-Forwarded-For"), trusted); ok {
		return client.String()
	}
	if realIP, ok := parseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ok {
		return realIP.String()
	}
	return peerAddr.String()
}

// forwardedClient walks the X-Forwarded-For entries in values from right to
// left and returns the first one that is not trusted. It reports false when
// every entry is trusted or the walk reaches an entry that is not an IP
// address before finding the client. Empty entries are skipped.
func forwardedClient(values []string, trusted []netip.Prefix) (netip.Addr, bool) {
	var entries []string
	for _, value := range values {
		entries = append(entries, strings.Split(value, ",")...)
	}
	for i := len(entries) - 1; i >= 0; i-- {
		entry := strings.TrimSpace(entries[i])
		if entry == "" {
			continue
		}
		addr, ok := parseIP(entry)
		if !ok {
			return netip.Addr{}, false
		}
		if !isTrusted(addr, trusted) {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

// parseIP parses s as an IP address in normal form: IPv4-mapped IPv6
// addresses become IPv4 and the zone is dropped.
func parseIP(s string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap().WithZone(""), true
}

// isTrusted reports whether addr is in one of the trusted networks.
func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
