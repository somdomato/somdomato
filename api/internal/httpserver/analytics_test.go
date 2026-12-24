package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Sem cookie de visitante ou com plataforma desconhecida, nada é gravado (o
// App vazio causaria pânico se o handler chegasse ao banco).
func TestTrackInstallRejectsInvalid(t *testing.T) {
	cases := []struct{ name, url, cookie string }{
		{"sem cookie", "/track/install?platform=ios", ""},
		{"sem plataforma", "/track/install", "abc"},
		{"plataforma desconhecida", "/track/install?platform=tv", "abc"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodPost, c.url, nil)
		if c.cookie != "" {
			r.AddCookie(&http.Cookie{Name: visitorCookieName, Value: c.cookie})
		}
		rec := httptest.NewRecorder()
		handleTrackInstall(&App{})(rec, r)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", c.name, rec.Code)
		}
	}
}
