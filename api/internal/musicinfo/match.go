package musicinfo

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// normalize deixa o texto comparável entre fontes: sem acentos, minúsculo,
// "&" vira "e" ("Bruno & Marrone" == "Bruno e Marrone" nas manchetes) e
// qualquer pontuação vira espaço simples.
func normalize(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	ascii, _, err := transform.String(t, s)
	if err != nil {
		ascii = s
	}
	ascii = strings.ToLower(strings.ReplaceAll(ascii, "&", " e "))
	var b strings.Builder
	for _, r := range ascii {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// containsPhrase diz se phrase aparece em text como palavras inteiras (após
// normalize) — "Leo" não casa com "Leonardo", nem "Fogo" com "Fogos".
func containsPhrase(text, phrase string) bool {
	p := normalize(phrase)
	if p == "" {
		return false
	}
	return strings.Contains(" "+normalize(text)+" ", " "+p+" ")
}

var (
	parenRe   = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]`)
	versionRe = regexp.MustCompile(`(?i)\s+-\s+.*$`)
)

// baseTitle remove complementos de versão que mudam de fonte para fonte —
// "(Ao Vivo)", "[Remix]", " - Acústico" — e normaliza o resto. É o título
// usado para confirmar que uma gravação encontrada é a mesma música.
func baseTitle(title string) string {
	t := parenRe.ReplaceAllString(title, "")
	t = versionRe.ReplaceAllString(t, "")
	if b := normalize(t); b != "" {
		return b
	}
	return normalize(title)
}

// safeURL aceita só URLs http(s) absolutas e, se hosts não for vazio, só
// as desses domínios (ou subdomínios). Devolve "" quando não passa — nada
// fora disso chega ao HTML.
func safeURL(raw string, hosts ...string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	if len(hosts) == 0 {
		return u.String()
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range hosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return u.String()
		}
	}
	return ""
}

var youtubeHosts = []string{"youtube.com", "youtu.be"}

func youtubeURL(raw string) string { return safeURL(raw, youtubeHosts...) }

func wikipediaURL(raw string) string { return safeURL(raw, "wikipedia.org") }

// officialURL descarta como "site oficial" links que na verdade são redes
// sociais, lojas ou agregadores (o MusicBrainz e o Wikidata às vezes os
// marcam assim) — esses não são o site do artista.
func officialURL(raw string) string {
	u := safeURL(raw)
	if u == "" {
		return ""
	}
	notOfficial := []string{
		"youtube.com", "youtu.be", "facebook.com", "instagram.com", "twitter.com", "x.com",
		"tiktok.com", "spotify.com", "deezer.com", "apple.com", "wikipedia.org", "wikidata.org",
		"musicbrainz.org", "discogs.com", "last.fm", "soundcloud.com", "myspace.com",
	}
	if safeURL(u, notOfficial...) != "" {
		return ""
	}
	return u
}
