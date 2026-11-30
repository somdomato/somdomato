// Package slug gera identificadores seguros para URLs e nomes de arquivo a
// partir de texto livre (nomes de artistas, vinhetas etc.). Fica fora de
// api/internal para poder ser usado pelos templates em web/templates.
package slug

import (
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Make normaliza o texto: remove acentos, baixa a caixa, troca qualquer
// sequência fora de [a-z0-9] por um único hífen e apara hífens nas pontas —
// ex.: "Zezé Di Camargo & Luciano" -> "zeze-di-camargo-luciano".
func Make(s string) string {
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
	if s := Make(name); s != "" {
		return "/artistas/" + s
	}
	return "/artistas/" + url.PathEscape(name)
}
