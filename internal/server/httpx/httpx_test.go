package httpx

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	trusted, err := ParsePrefixes("10.0.0.0/8, 192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, remote, cf, xff, want string
	}{
		{"untrusted peer ignores headers", "203.0.113.9:1", "198.51.100.1", "198.51.100.2", "203.0.113.9"},
		{"trusted peer, CF header", "10.1.2.3:1", "198.51.100.1", "198.51.100.2", "198.51.100.1"},
		{"trusted peer, XFF right-most untrusted", "192.0.2.1:1", "", "1.1.1.1, 198.51.100.2, 10.0.0.5", "198.51.100.2"},
		{"trusted peer, garbage headers", "10.1.2.3:1", "nope", "nope", "10.1.2.3"},
		{"ipv6 peer", "[2001:db8::1]:443", "198.51.100.1", "", "2001:db8::1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.cf != "" {
			r.Header.Set("CF-Connecting-IP", tc.cf)
		}
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := ClientIP(r, trusted).String(); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
	// No trusted proxies configured: always the peer.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.1.2.3:1"
	r.Header.Set("CF-Connecting-IP", "198.51.100.1")
	if got := ClientIP(r, nil).String(); got != "10.1.2.3" {
		t.Errorf("no trusted proxies: got %s", got)
	}
}

func TestIPPrefix(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	for remote, want := range map[string]string{
		"198.51.100.77:1":         "198.51.100.0/24",
		"[2001:db8:1:2:3::4]:1":   "2001:db8:1::/48",
		"[::ffff:198.51.100.7]:1": "198.51.100.0/24",
	} {
		r.RemoteAddr = remote
		if got := IPPrefix(ClientIP(r, nil)).String(); got != want {
			t.Errorf("%s: got %s, want %s", remote, got, want)
		}
	}
}
