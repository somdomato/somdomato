package deezerdl

import "testing"

// Do servidor fora do Brasil, o Deezer devolve sertanejo como 75 (ver
// brazilianGenreID): a busca precisa aceitá-lo.
func TestSearchGenreOK(t *testing.T) {
	cases := []struct {
		id   int
		want bool
	}{
		{sertanejoGenreID, true},
		{brazilianGenreID, true},
		{76, false},  // Axé/Forró
		{116, false}, // Rap/Hip Hop
		{0, false},
		{-1, false},
	}
	for _, c := range cases {
		if got := searchGenreOK(c.id); got != c.want {
			t.Errorf("searchGenreOK(%d) = %v, quer %v", c.id, got, c.want)
		}
	}
}

func TestArtistKey(t *testing.T) {
	same := [][2]string{
		{"Zezé Di Camargo & Luciano", "zeze di camargo e luciano"},
		{"Felipe e Rodrigo", "Felipe & Rodrigo"},
		{"  Henrique & Juliano ", "HENRIQUE & JULIANO"},
	}
	for _, c := range same {
		if ArtistKey(c[0]) != ArtistKey(c[1]) {
			t.Errorf("ArtistKey(%q) = %q, ArtistKey(%q) = %q; deveriam ser iguais", c[0], ArtistKey(c[0]), c[1], ArtistKey(c[1]))
		}
	}
	if ArtistKey("Jorge & Mateus") == ArtistKey("Jorge") {
		t.Error("ArtistKey não deveria juntar artistas diferentes")
	}
	if ArtistKey("&") != "" {
		t.Errorf("ArtistKey(\"&\") = %q, quer vazio", ArtistKey("&"))
	}
}
