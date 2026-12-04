package musicinfo

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
)

// NewsItem é uma notícia já filtrada, pronta para exibir.
type NewsItem struct {
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Source    string    `json:"source"`
	Published time.Time `json:"published"`
}

const (
	maxNews = 6
	// newsMaxAge descarta notícias antigas: a seção é "notícias", não
	// arquivo — e manchetes antigas costumam ser de homônimos esquecidos.
	newsMaxAge = 18 * 30 * 24 * time.Hour
)

// musicContext são termos que, numa manchete, indicam que o assunto é
// música. Exigidos quando o nome do artista é uma palavra só ("Daniel",
// "Leonardo"): sozinho ele casaria com qualquer pessoa de mesmo nome. Só
// termos fortes — "festival", "parceria" ou "lança" aparecem em manchetes
// de qualquer assunto e deixavam passar homônimos (políticos, atletas).
var musicContext = []string{
	"cantor", "cantora", "cantores", "dupla", "sertanejo", "sertaneja", "sertanejos", "musica", "musicas",
	"show", "shows", "album", "clipe", "turne", "hit", "hits", "single", "feat", "gravacao", "dvd",
	"violeiro", "modao", "cancao", "canta", "cantou", "cantar", "spotify", "musico",
}

// socialSources são redes sociais que o Google Notícias às vezes devolve
// como "veículo": são posts, não notícias.
var socialSources = map[string]bool{
	"instagram": true, "facebook": true, "tiktok": true, "x": true, "twitter": true,
	"youtube": true, "threads": true, "kwai": true, "pinterest": true, "linkedin": true,
}

func hasMusicContext(text string) bool {
	n := " " + normalize(text) + " "
	for _, w := range musicContext {
		if strings.Contains(n, " "+w+" ") {
			return true
		}
	}
	return false
}

// artistNewsFilter aceita só manchetes que citam o nome completo do artista
// como palavras inteiras. Para nomes de uma palavra, também exige um termo
// de música e que o nome não faça parte de um nome maior (ver
// standaloneName).
func artistNewsFilter(artist string) func(title string) bool {
	name := normalize(artist)
	single := len(strings.Fields(name)) < 2
	return func(title string) bool {
		if !containsPhrase(title, artist) {
			return false
		}
		return !single || (hasMusicContext(title) && standaloneName(title, name))
	}
}

// standaloneName diz se o nome (uma palavra, já normalizado) aparece na
// manchete sozinho, e não como parte do nome de outra pessoa: "Leonardo
// revela..." passa, "Daniel Vilela" e "diretor Leonardo Miranda" não —
// a palavra vizinha com inicial maiúscula indica sobrenome. A primeira
// palavra da manchete é ignorada (é maiúscula só por abrir a frase).
// Manchetes TODAS EM MAIÚSCULAS não permitem essa leitura e são recusadas.
func standaloneName(title, name string) bool {
	letters, upper := 0, 0
	for _, r := range title {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsUpper(r) {
				upper++
			}
		}
	}
	if letters == 0 || upper*10 > letters*6 {
		return false
	}

	words := strings.FieldsFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	capitalized := func(i int) bool {
		if i < 0 || i >= len(words) {
			return false
		}
		r := []rune(words[i])[0]
		return unicode.IsUpper(r)
	}
	for i, w := range words {
		if normalize(w) != name {
			continue
		}
		prevIsSurname := i > 1 && capitalized(i-1)
		if !prevIsSurname && !capitalized(i+1) {
			return true
		}
	}
	return false
}

// songNewsFilter exige na manchete o artista E o título da música — só o
// título casaria com qualquer notícia que use a mesma expressão.
func songNewsFilter(artist, title string) func(string) bool {
	base := baseTitle(title)
	return func(headline string) bool {
		return containsPhrase(headline, artist) && strings.Contains(" "+normalize(headline)+" ", " "+base+" ")
	}
}

// fetchNews busca no Google Notícias (RSS em português do Brasil) pela
// consulta query e devolve só os itens aprovados por accept.
func (s *Service) fetchNews(ctx context.Context, query string, accept func(string) bool) ([]NewsItem, error) {
	u := url.URL{Scheme: "https", Host: "news.google.com", Path: "/rss/search"}
	u.RawQuery = url.Values{"q": {query}, "hl": {"pt-BR"}, "gl": {"BR"}, "ceid": {"BR:pt-419"}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("google news respondeu %d", resp.StatusCode)
	}
	return parseNewsRSS(io.LimitReader(resp.Body, 2<<20), accept, time.Now())
}

func parseNewsRSS(r io.Reader, accept func(string) bool, now time.Time) ([]NewsItem, error) {
	var feed struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			PubDate string `xml:"pubDate"`
			Source  struct {
				Name string `xml:",chardata"`
			} `xml:"source"`
		} `xml:"channel>item"`
	}
	if err := xml.NewDecoder(r).Decode(&feed); err != nil {
		return nil, fmt.Errorf("lendo RSS de notícias: %w", err)
	}

	var out []NewsItem
	seen := map[string]bool{}
	for _, it := range feed.Items {
		source := strings.TrimSpace(it.Source.Name)
		title := strings.TrimSpace(it.Title)
		// O Google Notícias acrescenta " - Veículo" ao fim da manchete; o
		// nome do veículo não pode contar como menção ao artista.
		if source != "" {
			title = strings.TrimSpace(strings.TrimSuffix(title, " - "+source))
		}
		link := safeURL(it.Link)
		if title == "" || link == "" || socialSources[normalize(source)] || !accept(title) {
			continue
		}
		key := normalize(title)
		if seen[key] {
			continue
		}
		seen[key] = true

		var published time.Time
		if t, err := time.Parse(time.RFC1123, it.PubDate); err == nil {
			published = t
		} else if t, err := time.Parse(time.RFC1123Z, it.PubDate); err == nil {
			published = t
		}
		if !published.IsZero() && now.Sub(published) > newsMaxAge {
			continue
		}
		out = append(out, NewsItem{Title: title, URL: link, Source: source, Published: published})
	}
	// Mais recentes primeiro (o feed vem ordenado por relevância).
	sort.SliceStable(out, func(i, j int) bool { return out[i].Published.After(out[j].Published) })
	if len(out) > maxNews {
		out = out[:maxNews]
	}
	return out, nil
}
