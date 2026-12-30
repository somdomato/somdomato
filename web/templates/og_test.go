package templates

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/somdomato/somdomato/web/templates/components"
)

func TestOGImageURL(t *testing.T) {
	cases := map[string]string{
		"/covers/artistas/clayton-e-romario/cover.webp": "https://somdomato.com/og/covers/artistas/clayton-e-romario/cover.webp.jpg",
		"/covers/Zé & Cia/cover.jpg":                    "https://somdomato.com/og/covers/Z%C3%A9%20&%20Cia/cover.jpg.jpg",
		"/static/images/logotipo.svg":                   "https://somdomato.com/static/images/som-do-mato-og.jpg",
		"":                                              "https://somdomato.com/static/images/som-do-mato-og.jpg",
		"https://cdn.example/x.jpg":                     "https://cdn.example/x.jpg",
	}
	for in, want := range cases {
		if got := ogImageURL(in); got != want {
			t.Errorf("ogImageURL(%q) = %q, quero %q", in, got, want)
		}
	}
}

func TestShareURL(t *testing.T) {
	cases := []struct {
		genre string
		id    int64
		want  string
	}{
		{"geral", 9, "https://somdomato.com/?musica=9"},
		{"", 9, "https://somdomato.com/?musica=9"},
		{"gaucha", 9, "https://somdomato.com/?genre=gaucha&musica=9"},
		{"geral", 0, "https://somdomato.com/"},
	}
	for _, c := range cases {
		if got := shareURL(c.genre, c.id); got != c.want {
			t.Errorf("shareURL(%q, %d) = %q, quero %q", c.genre, c.id, got, c.want)
		}
	}
}

func TestOGMetaSharedSong(t *testing.T) {
	player := &components.PlayerData{
		Genre:  "geral",
		Now:    components.NowPlaying{ID: 1, Title: "Agora", Artist: "A", Cover: "/covers/a.webp"},
		Shared: &components.NowPlaying{ID: 9, Title: "Fundo da Grota", Artist: "Baitaca", Cover: "/covers/artistas/baitaca/cover.webp"},
	}
	var buf bytes.Buffer
	if err := ogMeta(player).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`content="Fundo da Grota – Baitaca"`,
		`property="og:url" content="https://somdomato.com/?musica=9"`,
		`property="og:image" content="https://somdomato.com/og/covers/artistas/baitaca/cover.webp.jpg"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("faltou %s em:\n%s", want, html)
		}
	}
}

func TestOGMetaDefaultImage(t *testing.T) {
	var buf bytes.Buffer
	if err := ogMeta(nil).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`property="og:image" content="https://somdomato.com/static/images/som-do-mato-og.jpg"`,
		`property="og:image:width" content="1200"`,
		`property="og:image:height" content="630"`,
		`name="twitter:image" content="https://somdomato.com/static/images/som-do-mato-og.jpg"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("faltou %s em:\n%s", want, html)
		}
	}
}
