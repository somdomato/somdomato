package httpserver

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientIPIgnoresForwardedFor(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("X-Forwarded-For", "9.9.9.9, 203.0.113.7")
	r.Header.Set("X-Real-IP", "203.0.113.7")
	if got := clientIP(r); got != "203.0.113.7" {
		t.Errorf("atrás do Nginx: %q", got)
	}
	r.RemoteAddr = "198.51.100.4:1234"
	if got := clientIP(r); got != "198.51.100.4" {
		t.Errorf("acesso direto: %q", got)
	}
}

func TestLimitKeyGroupsIPv6(t *testing.T) {
	key := func(addr string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		return limitKey(r)
	}
	if a, b := key("[2001:db8:1:2::1]:1"), key("[2001:db8:1:2:ffff::9]:1"); a != b {
		t.Errorf("mesmo /64 com chaves diferentes: %q %q", a, b)
	}
	if a, b := key("[2001:db8:1:2::1]:1"), key("[2001:db8:1:3::1]:1"); a == b {
		t.Errorf("redes diferentes com a mesma chave: %q", a)
	}
	if a, b := key("[::ffff:203.0.113.7]:1"), key("203.0.113.7:1"); a != b || b != "203.0.113.7" {
		t.Errorf("IPv4: %q %q", a, b)
	}
}

func TestRateLimiterForgetsIdleKeys(t *testing.T) {
	rl := newIPRateLimiter(1, 20*time.Millisecond)
	for _, ip := range []string{"a", "b", "c"} {
		if !rl.Allow(ip) || rl.Allow(ip) {
			t.Fatalf("limite de 1 não respeitado para %q", ip)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if !rl.Allow("d") || len(rl.hits) != 1 {
		t.Errorf("sobraram %d chaves", len(rl.hits))
	}
}

func TestDeezerImageURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://cdn-images.dzcdn.net/images/cover/x/250x250.jpg":  true,
		"https://e-cdns-images.dzcdn.net/images/cover/x/56x56.jpg": true,
		"https://api.deezer.com/album/1/image":                     true,
		"http://cdn-images.dzcdn.net/x.jpg":                        false,
		"https://evil.example/x.jpg":                               false,
		"https://dzcdn.net.evil.example/x.jpg":                     false,
		"javascript:alert(1)":                                      false,
		"":                                                         false,
	} {
		if got := deezerImageURL(raw); (got == raw && raw != "") != ok {
			t.Errorf("%q = %q", raw, got)
		}
	}
}
