package templates

import "testing"

func TestOGImageURL(t *testing.T) {
	cases := map[string]string{
		"/covers/artistas/clayton-e-romario/cover.webp": "https://somdomato.com/og/covers/artistas/clayton-e-romario/cover.webp",
		"/covers/Zé & Cia/cover.jpg":                    "https://somdomato.com/og/covers/Z%C3%A9%20&%20Cia/cover.jpg",
		"/static/images/logotipo.svg":                   "https://somdomato.com/static/images/logotipo-og.png",
		"":                                              "https://somdomato.com/static/images/logotipo-og.png",
		"https://cdn.example/x.jpg":                     "https://cdn.example/x.jpg",
	}
	for in, want := range cases {
		if got := ogImageURL(in); got != want {
			t.Errorf("ogImageURL(%q) = %q, quero %q", in, got, want)
		}
	}
}
