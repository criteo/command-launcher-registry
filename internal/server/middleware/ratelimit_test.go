package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("2001:db8:1::/48"),
	}
	tests := []struct {
		name       string
		remoteAddr string
		xff        []string // one element per X-Forwarded-For header line
		xRealIP    string
		trusted    []netip.Prefix
		want       string
	}{
		{name: "IPv4 peer with port", remoteAddr: "192.0.2.1:54321", want: "192.0.2.1"},
		{name: "IPv6 peer with port", remoteAddr: "[2001:db8::1]:54321", want: "2001:db8::1"},
		{name: "peer without port", remoteAddr: "192.0.2.1", want: "192.0.2.1"},
		{name: "IPv6 peer without port", remoteAddr: "2001:db8::1", want: "2001:db8::1"},
		{name: "peer that is not an IP is used as is", remoteAddr: "@", want: "@"},
		{name: "IPv4-mapped IPv6 peer is normalised", remoteAddr: "[::ffff:192.0.2.1]:443", want: "192.0.2.1"},
		{
			name:       "no trusted proxies ignores forwarded headers",
			remoteAddr: "10.1.2.3:1000", xff: []string{"198.51.100.7"}, xRealIP: "198.51.100.8",
			want: "10.1.2.3",
		},
		{
			name:       "untrusted peer with spoofed headers",
			remoteAddr: "192.0.2.1:1000", xff: []string{"198.51.100.7"}, xRealIP: "198.51.100.8",
			trusted: trusted, want: "192.0.2.1",
		},
		{
			name:       "trusted peer, single X-Forwarded-For",
			remoteAddr: "10.1.2.3:1000", xff: []string{"198.51.100.7"},
			trusted: trusted, want: "198.51.100.7",
		},
		{
			name:       "trusted peer, chain through another trusted proxy",
			remoteAddr: "10.1.2.3:1000", xff: []string{"198.51.100.7, 10.9.9.9"},
			trusted: trusted, want: "198.51.100.7",
		},
		{
			name:       "trusted peer, spoofed left-most entry",
			remoteAddr: "10.1.2.3:1000", xff: []string{"203.0.113.66, 198.51.100.7"},
			trusted: trusted, want: "198.51.100.7",
		},
		{
			name:       "trusted peer, several header lines",
			remoteAddr: "10.1.2.3:1000", xff: []string{"203.0.113.66", "198.51.100.7, 10.9.9.9"},
			trusted: trusted, want: "198.51.100.7",
		},
		{
			name:       "trusted IPv6 peer, IPv6 client",
			remoteAddr: "[2001:db8:1::5]:1000", xff: []string{"2001:db8:2::7"},
			trusted: trusted, want: "2001:db8:2::7",
		},
		{
			name:       "trusted peer, IPv4-mapped IPv6 client is normalised",
			remoteAddr: "10.1.2.3:1000", xff: []string{"::ffff:198.51.100.7"},
			trusted: trusted, want: "198.51.100.7",
		},
		{
			name:       "trusted peer, empty entries are skipped",
			remoteAddr: "10.1.2.3:1000", xff: []string{"198.51.100.7,, "},
			trusted: trusted, want: "198.51.100.7",
		},
		{
			name:       "trusted peer, garbage X-Forwarded-For falls back to peer",
			remoteAddr: "10.1.2.3:1000", xff: []string{"not-an-ip"},
			trusted: trusted, want: "10.1.2.3",
		},
		{
			name:       "trusted peer, garbage before the client stops the walk",
			remoteAddr: "10.1.2.3:1000", xff: []string{"198.51.100.7, garbage, 10.9.9.9"},
			trusted: trusted, want: "10.1.2.3",
		},
		{
			name:       "trusted peer, garbage X-Forwarded-For falls back to X-Real-IP",
			remoteAddr: "10.1.2.3:1000", xff: []string{"198.51.100.7:4567"}, xRealIP: "198.51.100.8",
			trusted: trusted, want: "198.51.100.8",
		},
		{
			name:       "trusted peer, only trusted entries falls back to peer",
			remoteAddr: "10.1.2.3:1000", xff: []string{"10.9.9.9, 10.8.8.8"},
			trusted: trusted, want: "10.1.2.3",
		},
		{
			name:       "trusted peer, X-Real-IP",
			remoteAddr: "10.1.2.3:1000", xRealIP: " 198.51.100.8 ",
			trusted: trusted, want: "198.51.100.8",
		},
		{
			name:       "trusted peer, X-Forwarded-For wins over X-Real-IP",
			remoteAddr: "10.1.2.3:1000", xff: []string{"198.51.100.7"}, xRealIP: "198.51.100.8",
			trusted: trusted, want: "198.51.100.7",
		},
		{
			name:       "trusted peer, garbage X-Real-IP falls back to peer",
			remoteAddr: "10.1.2.3:1000", xRealIP: "nope",
			trusted: trusted, want: "10.1.2.3",
		},
		{
			name:       "trusted IPv4-mapped peer",
			remoteAddr: "[::ffff:10.1.2.3]:1000", xff: []string{"198.51.100.7"},
			trusted: trusted, want: "198.51.100.7",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tt.remoteAddr
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if tt.xRealIP != "" {
				r.Header.Set("X-Real-IP", tt.xRealIP)
			}
			if got := ClientIP(r, tt.trusted); got != tt.want {
				t.Errorf("ClientIP() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRateLimiter(t *testing.T) {
	type request struct {
		remoteAddr string
		xff        string
		wantStatus int
	}
	tests := []struct {
		name        string
		trusted     []netip.Prefix
		requests    []request
		wantLimited int
	}{
		{
			name: "same IP on different ports shares one bucket",
			requests: []request{
				{remoteAddr: "192.0.2.1:1000", wantStatus: http.StatusOK},
				{remoteAddr: "192.0.2.1:1001", wantStatus: http.StatusOK},
				{remoteAddr: "192.0.2.1:1002", wantStatus: http.StatusTooManyRequests},
			},
			wantLimited: 1,
		},
		{
			name: "random X-Forwarded-For from an untrusted peer does not bypass the limit",
			requests: []request{
				{remoteAddr: "192.0.2.1:1000", xff: "198.51.100.1", wantStatus: http.StatusOK},
				{remoteAddr: "192.0.2.1:1001", xff: "198.51.100.2", wantStatus: http.StatusOK},
				{remoteAddr: "192.0.2.1:1002", xff: "198.51.100.3", wantStatus: http.StatusTooManyRequests},
				{remoteAddr: "192.0.2.1:1003", xff: "198.51.100.4", wantStatus: http.StatusTooManyRequests},
			},
			wantLimited: 2,
		},
		{
			name:    "clients behind a trusted proxy get their own buckets",
			trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/32")},
			requests: []request{
				{remoteAddr: "10.0.0.1:1000", xff: "198.51.100.1", wantStatus: http.StatusOK},
				{remoteAddr: "10.0.0.1:1001", xff: "198.51.100.1", wantStatus: http.StatusOK},
				{remoteAddr: "10.0.0.1:1002", xff: "198.51.100.2", wantStatus: http.StatusOK},
				{remoteAddr: "10.0.0.1:1003", xff: "198.51.100.1", wantStatus: http.StatusTooManyRequests},
			},
			wantLimited: 1,
		},
		{
			name: "different IPs are not limited",
			requests: []request{
				{remoteAddr: "192.0.2.1:1000", wantStatus: http.StatusOK},
				{remoteAddr: "192.0.2.2:1000", wantStatus: http.StatusOK},
				{remoteAddr: "192.0.2.3:1000", wantStatus: http.StatusOK},
			},
			wantLimited: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limited := 0
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			})
			handler := NewRateLimiter(2, RateLimitOptions{
				TrustedProxies: tt.trusted,
				OnLimited:      func() { limited++ },
			})(next)

			for i, req := range tt.requests {
				r := httptest.NewRequest(http.MethodGet, "/", nil)
				r.RemoteAddr = req.remoteAddr
				if req.xff != "" {
					r.Header.Set("X-Forwarded-For", req.xff)
				}
				rec := httptest.NewRecorder()
				before := limited
				handler.ServeHTTP(rec, r)

				if rec.Code != req.wantStatus {
					t.Fatalf("request %d: status = %d, want %d", i, rec.Code, req.wantStatus)
				}
				wantCalls := 0
				if req.wantStatus == http.StatusTooManyRequests {
					wantCalls = 1
					if got := rec.Header().Get("Retry-After"); got != "60" {
						t.Errorf("request %d: Retry-After = %q, want 60", i, got)
					}
				}
				if got := limited - before; got != wantCalls {
					t.Errorf("request %d: OnLimited called %d times, want %d", i, got, wantCalls)
				}
			}
			if limited != tt.wantLimited {
				t.Errorf("OnLimited called %d times in total, want %d", limited, tt.wantLimited)
			}
		})
	}
}

func TestRateLimiter_NilOnLimited(t *testing.T) {
	handler := NewRateLimiter(1, RateLimitOptions{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for i, want := range []int{http.StatusOK, http.StatusTooManyRequests} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Errorf("request %d: status = %d, want %d", i, rec.Code, want)
		}
	}
}
