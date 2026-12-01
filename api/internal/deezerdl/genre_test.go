package deezerdl

import "testing"

// Do servidor fora do Brasil, o Deezer devolve sertanejo como 75 (ver
// brazilianGenreID): a busca precisa aceitá-lo; o modo estrito, não.
func TestGenreRules(t *testing.T) {
	cases := []struct {
		id             int
		search, strict bool
	}{
		{sertanejoGenreID, true, true},
		{brazilianGenreID, true, false},
		{76, false, false},  // Axé/Forró
		{116, false, false}, // Rap/Hip Hop
		{0, false, false},
		{-1, false, false},
	}
	for _, c := range cases {
		if got := searchGenreOK(c.id); got != c.search {
			t.Errorf("searchGenreOK(%d) = %v, quer %v", c.id, got, c.search)
		}
		if got := strictGenreOK(c.id); got != c.strict {
			t.Errorf("strictGenreOK(%d) = %v, quer %v", c.id, got, c.strict)
		}
	}
}
