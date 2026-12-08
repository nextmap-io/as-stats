package middleware

import (
	"net/http"
	"net/netip"
	"testing"
)

// Behind a host proxy that forwards to a published Docker port, nginx sees the
// bridge gateway and appends it: without API_TRUSTED_PROXIES every client
// would share that one address (one rate-limit bucket for everybody).
func TestClientIPSkipsConfiguredForwardingHops(t *testing.T) {
	SetTrustedProxies([]netip.Prefix{netip.MustParsePrefix("172.18.0.1/32")})
	t.Cleanup(func() { SetTrustedProxies(nil) })

	tests := []struct {
		name, xff, want string
	}{
		{"caddy -> docker gateway -> nginx", "203.0.113.9, 172.18.0.1", "203.0.113.9"},
		{"client-sent junk stays to the left", "1.2.3.4, 203.0.113.9, 172.18.0.1", "203.0.113.9"},
		{"client on a private range is not skipped", "1.2.3.4, 10.20.30.40, 172.18.0.1", "10.20.30.40"},
		{"a client cannot hide behind the hop address", "172.18.0.1, 172.18.0.1", "172.18.0.1"},
		{"IPv4-mapped hop", "203.0.113.9, ::ffff:172.18.0.1", "203.0.113.9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := http.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = "172.18.0.3:4242"
			r.Header.Set("X-Forwarded-For", tt.xff)
			if got := ClientIP(r); got != tt.want {
				t.Errorf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}

	// The hop list never makes an untrusted peer's headers count.
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "198.51.100.1:4242"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 172.18.0.1")
	if got := ClientIP(r); got != "198.51.100.1" {
		t.Errorf("untrusted peer: ClientIP = %q", got)
	}
}

func TestClientIPWithoutHopsKeepsRightMost(t *testing.T) {
	SetTrustedProxies(nil)
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "172.18.0.3:4242"
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 172.18.0.1")
	if got := ClientIP(r); got != "172.18.0.1" {
		t.Errorf("ClientIP = %q, want the right-most entry", got)
	}
}
