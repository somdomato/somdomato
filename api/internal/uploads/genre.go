package uploads

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/deezerdl"
	"github.com/somdomato/somdomato/api/models"
)

// ArtistGenres conta as músicas de um artista no acervo por categoria.
type ArtistGenres map[string]int

// Top devolve a categoria mais comum, ou "" se o artista não está no acervo.
// No empate, uma categoria específica ganha de "geral", que também é o
// destino de tudo que ninguém classificou.
func (g ArtistGenres) Top() string {
	best := ""
	for _, genre := range config.AllGenres {
		k := string(genre)
		n := g[k]
		if n == 0 {
			continue
		}
		if best == "" || n > g[best] || (n == g[best] && best == string(config.DefaultGenre)) {
			best = k
		}
	}
	return best
}

// featSep separa o artista principal das participações. "&" e "e" ficam de
// fora: quase sempre são o nome de uma dupla.
var featSep = regexp.MustCompile(`(?i)\s*[,;/]\s*|[\s(\[]+(?:feat|ft|part|participação|participacao)(?:\.|\s)`)

func mainArtist(artist string) string {
	if loc := featSep.FindStringIndex(artist); loc != nil {
		return strings.TrimSpace(artist[:loc[0]])
	}
	return artist
}

// GenresByArtist consulta o acervo uma única vez e devolve, para cada nome
// pedido, a contagem de categorias das músicas dele. Procura o nome completo
// e, na falta dele, o artista principal (sem as participações).
func (s *Store) GenresByArtist(ctx context.Context, artists ...string) (map[string]ArtistGenres, error) {
	rows, err := s.pool.Query(ctx, `SELECT artist, genre, count(*) FROM songs GROUP BY artist, genre`)
	if err != nil {
		return nil, fmt.Errorf("consultando categorias dos artistas: %w", err)
	}
	defer rows.Close()

	byKey := map[string]ArtistGenres{}
	add := func(key, genre string, n int) {
		if key == "" {
			return
		}
		if byKey[key] == nil {
			byKey[key] = ArtistGenres{}
		}
		byKey[key][genre] += n
	}
	for rows.Next() {
		var artist, genre string
		var n int
		if err := rows.Scan(&artist, &genre, &n); err != nil {
			return nil, err
		}
		full, main := deezerdl.ArtistKey(artist), deezerdl.ArtistKey(mainArtist(artist))
		add(full, genre, n)
		if main != full {
			add(main, genre, n)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make(map[string]ArtistGenres, len(artists))
	for _, a := range artists {
		g := byKey[deezerdl.ArtistKey(a)]
		if g == nil {
			g = byKey[deezerdl.ArtistKey(mainArtist(a))]
		}
		out[a] = g
	}
	return out, nil
}

// resolveGenre decide a categoria inicial: a escolhida pela pessoa ou, em
// branco, a do acervo. nil, nil = sem categoria até a avaliação.
func (s *Store) resolveGenre(ctx context.Context, chosen, artist string) (genre, source *string) {
	src := models.GenreManual
	if !config.IsValidGenre(chosen) {
		// Falha na consulta não impede o envio: o avaliador consulta de novo.
		found, err := s.GenresByArtist(ctx, artist)
		if err != nil {
			return nil, nil
		}
		chosen, src = found[artist].Top(), models.GenreCatalog
	}
	if chosen == "" {
		return nil, nil
	}
	return &chosen, &src
}
