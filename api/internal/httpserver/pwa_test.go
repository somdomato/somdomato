package httpserver

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/web"
)

// Um ícone ou captura faltando faz o navegador recusar a instalação em
// silêncio: confere que todo arquivo citado no manifesto está embutido.
func TestManifestAssetsExist(t *testing.T) {
	rec := httptest.NewRecorder()
	handleManifest(rec, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))
	var m struct {
		Icons       []manifestIcon       `json:"icons"`
		Screenshots []manifestScreenshot `json:"screenshots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	var srcs []string
	for _, i := range m.Icons {
		srcs = append(srcs, i.Src)
	}
	for _, s := range m.Screenshots {
		srcs = append(srcs, s.Src)
	}
	for _, g := range config.AllGenres { // fotos dos cartões de rádio
		srcs = append(srcs, "/static/images/app/"+string(g)+".webp")
	}
	if len(m.Icons) == 0 || len(m.Screenshots) == 0 {
		t.Fatal("manifesto sem ícones ou capturas")
	}
	for _, src := range srcs {
		if _, err := fs.Stat(web.StaticFS(), strings.TrimPrefix(src, "/static/")); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestServiceWorkerVersion(t *testing.T) {
	rec := httptest.NewRecorder()
	handleServiceWorker(rec, httptest.NewRequest(http.MethodGet, "/sw.js", nil))
	body := rec.Body.String()
	if strings.Contains(body, "__VERSION__") || !strings.Contains(body, web.AssetVersion()) {
		t.Error("sw.js sem a versão dos assets")
	}
}

func TestAppGenre(t *testing.T) {
	cases := []struct {
		url, cookie string
		want        config.Genre
	}{
		{"/app", "", config.GenreGeral},
		{"/app", "modao", config.GenreModao},
		{"/app", "invalida", config.GenreGeral},
		{"/app?genre=gaucha", "modao", config.GenreGaucha},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, c.url, nil)
		if c.cookie != "" {
			r.AddCookie(&http.Cookie{Name: appGenreCookie, Value: c.cookie})
		}
		if got := appGenre(r); got != c.want {
			t.Errorf("%s cookie=%q: %q, quero %q", c.url, c.cookie, got, c.want)
		}
	}
}
