package httpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/somdomato/somdomato/api/internal/ornaments"
	"github.com/somdomato/somdomato/api/internal/settings"
)

func TestLogoOrnamentRespectsConfig(t *testing.T) {
	xmas := time.Date(2026, 12, 24, 12, 0, 0, 0, ornaments.Brasilia)
	cases := []struct {
		cfg  settings.Ornaments
		want string
	}{
		{settings.DefaultOrnaments(), "natal"},
		{settings.Ornaments{Enabled: false}, ""},
		{settings.Ornaments{Enabled: true, Disabled: []string{"natal"}}, ""},
	}
	for _, c := range cases {
		app := &App{}
		app.ornamentsCfg.Store(&c.cfg)
		if got := app.logoOrnament(xmas).ID; got != c.want {
			t.Errorf("%+v: %q, quero %q", c.cfg, got, c.want)
		}
	}
}

func TestParseOrnamentsForm(t *testing.T) {
	form := url.Values{"enabled": {"1"}, "on": {"natal", "pascoa", "inventado"}}
	r := httptest.NewRequest(http.MethodPost, adminOrnamentsPath, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cfg, err := parseOrnamentsForm(r)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Allows("natal") || !cfg.Allows("pascoa") || cfg.Allows("carnaval") {
		t.Errorf("configuração inesperada: %+v", cfg)
	}
	if len(cfg.Disabled) != len(ornaments.All)-2 {
		t.Errorf("desligados: %v", cfg.Disabled)
	}
}

func TestRenderDisallowsStaleHTML(t *testing.T) {
	for preset, want := range map[string]string{"": "no-store", "private, max-age=300": "private, max-age=300"} {
		rec := httptest.NewRecorder()
		if preset != "" {
			rec.Header().Set("Cache-Control", preset)
		}
		render(rec, templ.NopComponent)
		if got := rec.Header().Get("Cache-Control"); got != want {
			t.Errorf("handler definiu %q: saiu %q, quero %q", preset, got, want)
		}
	}
}
