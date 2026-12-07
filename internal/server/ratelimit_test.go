package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"

	"github.com/criteo/command-launcher-registry/internal/config"
	"github.com/criteo/command-launcher-registry/internal/server/handlers"
	"github.com/criteo/command-launcher-registry/internal/server/servertest"
)

// serverRateLimit is the per-client limit NewHandler installs.
const serverRateLimit = 100

// get sends GET path to app from remoteAddr, with X-Forwarded-For set to
// xff when it is not empty, and returns the recorded response.
func get(app *servertest.App, path, remoteAddr, xff string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.RemoteAddr = remoteAddr
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	rec := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, r)
	return rec
}

func rateLimitExceeded(t *testing.T, app *servertest.App, remoteAddr string) uint64 {
	t.Helper()
	rec := get(app, "/api/v1/metrics", remoteAddr, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/metrics: status = %d, want 200; body: %s", rec.Code, rec.Body)
	}
	var metrics handlers.MetricsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &metrics); err != nil {
		t.Fatalf("decode metrics: %v; body: %s", err, rec.Body)
	}
	return metrics.ByStatus["rate_limit_exceeded"]
}

func TestRateLimit_CountsRejections(t *testing.T) {
	app := servertest.New(t)

	for i := range serverRateLimit {
		// A new port per request, as a new TCP connection would have.
		if rec := get(app, "/api/v1/health", "192.0.2.1:"+strconv.Itoa(1000+i), ""); rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, rec.Code)
		}
	}
	for i := range 2 {
		rec := get(app, "/api/v1/health", "192.0.2.1:9999", "198.51.100.1")
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("request over the limit %d: status = %d, want 429", i, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "60" {
			t.Errorf("Retry-After = %q, want 60", got)
		}
	}

	if got := rateLimitExceeded(t, app, "192.0.2.2:1000"); got != 2 {
		t.Errorf("rate_limit_exceeded = %d, want 2", got)
	}
}

func TestRateLimit_TrustedProxies(t *testing.T) {
	app := servertest.New(t, func(cfg *config.Config) {
		cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	})

	for i := range serverRateLimit {
		if rec := get(app, "/api/v1/health", "10.0.0.1:1000", "198.51.100.1"); rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, rec.Code)
		}
	}
	if rec := get(app, "/api/v1/health", "10.0.0.2:1000", "198.51.100.1"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("client over the limit through another proxy: status = %d, want 429", rec.Code)
	}
	if rec := get(app, "/api/v1/health", "10.0.0.1:1000", "198.51.100.2"); rec.Code != http.StatusOK {
		t.Fatalf("another client behind the same proxy: status = %d, want 200", rec.Code)
	}

	if got := rateLimitExceeded(t, app, "192.0.2.2:1000"); got != 1 {
		t.Errorf("rate_limit_exceeded = %d, want 1", got)
	}
}
