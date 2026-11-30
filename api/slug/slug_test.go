package slug

import "testing"

func TestArtistPath(t *testing.T) {
	cases := map[string]string{
		"Alan & Aladim":             "/artistas/alan-aladim",
		"Zezé Di Camargo & Luciano": "/artistas/zeze-di-camargo-luciano",
		"  Chitãozinho e Xororó ":   "/artistas/chitaozinho-e-xororo",
		"Panda":                     "/artistas/panda",
		"&&&":                       "/artistas/&&&",
	}
	for in, want := range cases {
		if got := ArtistPath(in); got != want {
			t.Errorf("ArtistPath(%q) = %q, quero %q", in, got, want)
		}
	}
}
