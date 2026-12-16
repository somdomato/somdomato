package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLegacySongRedirect(t *testing.T) {
	mux := http.NewServeMux()
	registerPublicRoutes(mux, &App{})

	cases := map[string]string{
		"/artistas/panda/evidencias":         "/musicas/panda/evidencias",
		"/artistas/panda/evidencias?a=1&b=2": "/musicas/panda/evidencias?a=1&b=2",
		"/artistas/AC%2FDC/%C3%A9":           "/musicas/AC%2FDC/%C3%A9",
	}
	for in, want := range cases {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, in, nil))
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want {
			t.Errorf("%s: %d %q, quero 301 %q", in, rec.Code, rec.Header().Get("Location"), want)
		}
	}
}
