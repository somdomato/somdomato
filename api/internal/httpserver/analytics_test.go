package httpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/somdomato/somdomato/api/config"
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

func TestTrackNickValidates(t *testing.T) {
	const chat = "https://gamja.somdomato.com"
	cases := []struct {
		name, origin, nick string
		want               int
	}{
		{"outra origem", "https://exemplo.com", "Zeca", http.StatusForbidden},
		{"sem origem", "", "Zeca", http.StatusForbidden},
		{"vazio", chat, "", http.StatusBadRequest},
		{"controle", chat, "a\nb", http.StatusBadRequest},
		{"longo", chat, strings.Repeat("a", 65), http.StatusBadRequest},
		{"válido", chat, "{sdm_abc}", http.StatusNoContent},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodPost, "/track/nick", strings.NewReader(url.Values{"nick": {c.nick}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", c.origin)
		rec := httptest.NewRecorder()
		handleTrackNick(&App{Cfg: &config.Config{Env: "production"}})(rec, r)
		if rec.Code != c.want {
			t.Errorf("%s: status %d, esperado %d", c.name, rec.Code, c.want)
		}
	}
}
