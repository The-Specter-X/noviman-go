package noviman

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRateLimitClientIP(t *testing.T) {
	trusted, err := ParseTrustedProxies("127.0.0.1, 2001:db8:1::/48")
	if err != nil {
		t.Fatal(err)
	}
	const proxy = "127.0.0.1:1234"
	const reader = "192.0.2.21"
	const edge = "2001:db8:1::9"
	tests := []struct {
		name    string
		proxies TrustedProxies
		peer    string
		fields  []string
		want    string
	}{
		{"default uses TCP peer", nil, proxy, []string{reader}, "127.0.0.1"},
		{"direct reader", trusted, reader + ":4123", []string{edge}, reader},
		{"no forwarding header", trusted, proxy, nil, "127.0.0.1"},
		{"two trusted hops", trusted, proxy, []string{reader + ", " + edge}, reader},
		{"repeated header fields", trusted, proxy, []string{"198.51.100.2", reader, edge}, reader},
		{"IPv6 reader", trusted, "[" + edge + "]:443", []string{"2001:db8:2::1"}, "2001:db8:2::1"},
		{"mapped IPv4", trusted, "[::ffff:127.0.0.1]:1234", []string{"::ffff:" + reader}, reader},
		{"malformed hop", trusted, proxy, []string{reader + ", unknown, " + edge}, edge},
		{"empty final hop", trusted, proxy, []string{reader + ","}, "127.0.0.1"},
		{"invalid TCP peer", trusted, "", []string{reader}, "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tt.peer
			for _, value := range tt.fields {
				r.Header.Add("X-Forwarded-For", value)
			}
			if got := tt.proxies.clientIP(r); got != tt.want {
				t.Errorf("client IP = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTrustedProxyConfiguration(t *testing.T) {
	proxies, err := ParseTrustedProxies("")
	if err != nil || len(proxies) != 0 {
		t.Fatalf("empty configuration returned %v, %v", proxies, err)
	}
	for _, value := range []string{"localhost", "127.0.0.1,", "192.0.2.0/33", "::ffff:192.0.2.7/95", "::ffff:192.0.2.7/24"} {
		if _, err := ParseTrustedProxies(value); err == nil {
			t.Errorf("accepted invalid proxy setting %q", value)
		}
	}
}

func TestMappedProxyPrefixes(t *testing.T) {
	for _, tt := range []struct{ setting, want string }{
		{"::ffff:192.0.2.7", "192.0.2.7/32"},
		{"::ffff:192.0.2.7/120", "192.0.2.0/24"},
		{"::ffff:0:0/96", "0.0.0.0/0"},
	} {
		proxies, err := ParseTrustedProxies(tt.setting)
		if err != nil || len(proxies) != 1 || proxies[0].String() != tt.want {
			t.Errorf("ParseTrustedProxies(%q) = %v, %v; want %s", tt.setting, proxies, err, tt.want)
		}
	}
}

func TestProxiedReadersHaveIndependentQuotas(t *testing.T) {
	proxies, err := ParseTrustedProxies("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(&Store{Config: Config{TrustedProxies: proxies}})
	s.route("GET /api/test", "test", "public", 1, func(*call) any { return nil })

	for _, tt := range []struct {
		reader string
		status int
	}{
		{"192.0.2.1", http.StatusNoContent},
		{"192.0.2.2", http.StatusNoContent},
		{"192.0.2.1", http.StatusTooManyRequests},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/test", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-Forwarded-For", tt.reader)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tt.status {
			t.Fatalf("reader %s received HTTP %d, want %d", tt.reader, w.Code, tt.status)
		}
	}
}
