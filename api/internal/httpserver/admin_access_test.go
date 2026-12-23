package httpserver

import (
	"net/http/httptest"
	"testing"
)

func TestRealIP(t *testing.T) {
	for _, c := range []struct{ remote, header, want string }{
		{"127.0.0.1:1", "200.1.2.3", "200.1.2.3"},
		{"[::1]:1", "2804::1", "2804::1"},
		{"127.0.0.1:1", "", "127.0.0.1"},
		{"127.0.0.1:1", "lixo", "127.0.0.1"},
		{"200.9.9.9:1", "1.1.1.1", "200.9.9.9"}, // cabeçalho forjado
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		r.Header.Set("X-Real-IP", c.header)
		r.Header.Set("X-Forwarded-For", "9.9.9.9")
		if got := realIP(r).String(); got != c.want {
			t.Errorf("realIP(%s, %q) = %s, quero %s", c.remote, c.header, got, c.want)
		}
	}
}
