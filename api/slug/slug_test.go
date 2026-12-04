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

func TestSongSlugs(t *testing.T) {
	got := SongSlugs([]int64{10, 11, 12, 13}, []string{"Evidências", "Evidências", "&&&", "Boate Azul"})
	want := []string{"evidencias", "evidencias-11", "12", "boate-azul"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("SongSlugs[%d] = %q, quero %q", i, got[i], want[i])
		}
	}
	if p := SongPath("Zezé Di Camargo & Luciano", "e-o-amor"); p != "/artistas/zeze-di-camargo-luciano/e-o-amor" {
		t.Errorf("SongPath = %q", p)
	}
}
