package autodownload

import (
	"testing"

	"github.com/somdomato/somdomato/api/internal/deezerdl"
)

func TestAccept(t *testing.T) {
	trusted := candidate{Artist: deezerdl.Artist{ID: 1, Name: "Henrique & Juliano"}, trusted: true}
	untrusted := candidate{Artist: deezerdl.Artist{ID: 2, Name: "Fulano"}}
	own := &deezerdl.SearchResult{ArtistID: 1}
	feat := &deezerdl.SearchResult{ArtistID: 99} // participação em faixa de outro artista
	ownUntrusted := &deezerdl.SearchResult{ArtistID: 2}

	cases := []struct {
		name  string
		class deezerdl.AlbumClass
		a     candidate
		t     *deezerdl.SearchResult
		want  bool
	}{
		{"sertanejo, acervo", deezerdl.AlbumSertanejo, trusted, own, true},
		{"sertanejo, fora do acervo", deezerdl.AlbumSertanejo, untrusted, ownUntrusted, true},
		{"brasileiro, acervo, artista principal", deezerdl.AlbumBrazilian, trusted, own, true},
		{"brasileiro, acervo, só participação", deezerdl.AlbumBrazilian, trusted, feat, false},
		{"brasileiro, fora do acervo", deezerdl.AlbumBrazilian, untrusted, ownUntrusted, false},
		{"outro gênero, acervo", deezerdl.AlbumOther, trusted, own, false},
	}
	for _, c := range cases {
		if got := accept(c.class, c.a, c.t); got != c.want {
			t.Errorf("%s: accept = %v, quer %v", c.name, got, c.want)
		}
	}
}
