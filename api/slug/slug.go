// Package slug gera identificadores seguros para URLs e nomes de arquivo a
// partir de texto livre (nomes de artistas, vinhetas etc.). Fica fora de
// api/internal para poder ser usado pelos templates em web/templates.
package slug

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Make normaliza o texto: remove acentos, baixa a caixa, troca "&" por "e",
// troca qualquer sequência fora de [a-z0-9] por um único hífen e apara
// hífens nas pontas — ex.: "Zezé Di Camargo & Luciano" ->
// "zeze-di-camargo-e-luciano". O "&" vira "e" para "Clayton & Romário" não
// colidir com "Clayton Romário".
func Make(s string) string {
	return makeSlug(strings.ReplaceAll(s, "&", " e "))
}

// Legacy é o slug do formato antigo, em que "&" era descartado
// ("clayton-romario"). Serve só para redirecionar links antigos para a URL
// canônica de Make.
func Legacy(s string) string { return makeSlug(s) }

func makeSlug(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}

	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	ascii, _, err := transform.String(t, s)
	if err != nil {
		ascii = s
	}
	ascii = strings.ToLower(ascii)

	var b strings.Builder
	lastHyphen := false
	for _, r := range ascii {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastHyphen = false
		default:
			if !lastHyphen && b.Len() > 0 {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// ArtistPath devolve a URL pública da página do artista (/artistas/{slug}).
// Se o nome não gerar slug (só símbolos), cai no nome escapado para a rota
// continuar resolvendo.
func ArtistPath(name string) string {
	return "/artistas/" + artistSegment(name)
}

func artistSegment(name string) string {
	if s := Make(name); s != "" {
		return s
	}
	return url.PathEscape(name)
}

// SongPath devolve a URL pública da página de uma música
// (/musicas/{artista}/{musica}). songSlug vem de SongSlugs, que já resolve
// títulos sem slug e títulos repetidos do mesmo artista.
func SongPath(artist, songSlug string) string {
	return "/musicas/" + artistSegment(artist) + "/" + songSlug
}

// SongSlugs atribui um slug único a cada música de um mesmo artista, na
// ordem recebida: a primeira ocorrência de um título usa só o slug do título
// ("evidencias"); repetições (ou títulos só com símbolos) ganham o id como
// sufixo ("evidencias-123", "123") — assim a URL é estável e nunca ambígua.
func SongSlugs(ids []int64, titles []string) []string {
	out := make([]string, len(ids))
	seen := make(map[string]bool, len(ids))
	for i, id := range ids {
		base := Make(titles[i])
		idStr := strconv.FormatInt(id, 10)
		switch {
		case base == "":
			out[i] = idStr
		case seen[base]:
			out[i] = base + "-" + idStr
		default:
			out[i] = base
		}
		seen[base] = true
	}
	return out
}
