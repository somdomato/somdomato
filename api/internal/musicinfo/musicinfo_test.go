package musicinfo

import (
	"strings"
	"testing"
	"time"
)

func TestContainsPhrase(t *testing.T) {
	cases := []struct {
		text, phrase string
		want         bool
	}{
		{"Bruno e Marrone lançam novo álbum", "Bruno & Marrone", true},
		{"Zezé Di Camargo faz show em Goiânia", "Zeze di Camargo", true},
		{"Leonardo DiCaprio estreia filme", "Leo", false},
		{"Fogos de artifício no réveillon", "Fogo", false},
		{"Henrique & Juliano anunciam turnê", "Henrique e Juliano", true},
		{"Henrique fala sobre Juliano", "Henrique & Juliano", false},
	}
	for _, c := range cases {
		if got := containsPhrase(c.text, c.phrase); got != c.want {
			t.Errorf("containsPhrase(%q, %q) = %v, want %v", c.text, c.phrase, got, c.want)
		}
	}
}

func TestBaseTitle(t *testing.T) {
	cases := map[string]string{
		"Evidências (Ao Vivo)":    "evidencias",
		"Evidências - Ao Vivo":    "evidencias",
		"Evidências [Remastered]": "evidencias",
		"É o Amor":                "e o amor",
		"(Intro)":                 "intro",
	}
	for in, want := range cases {
		if got := baseTitle(in); got != want {
			t.Errorf("baseTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestURLValidation(t *testing.T) {
	if youtubeURL("https://www.youtube.com/channel/UCabc") == "" {
		t.Error("youtube.com deveria passar")
	}
	if youtubeURL("https://evil-youtube.com/x") != "" || youtubeURL("https://youtube.com.evil.net/x") != "" {
		t.Error("domínios parecidos com o YouTube não podem passar")
	}
	if wikipediaURL("javascript:alert(1)") != "" || wikipediaURL("https://pt.wikipedia.org/wiki/X") == "" {
		t.Error("validação da Wikipedia incorreta")
	}
	if officialURL("https://www.instagram.com/artista") != "" {
		t.Error("rede social não é site oficial")
	}
	if officialURL("https://artista.com.br") == "" {
		t.Error("site próprio deveria passar")
	}
	if safeURL("https://user:pass@site.com") != "" {
		t.Error("URL com credenciais não pode passar")
	}
}

func TestLinksFromRelations(t *testing.T) {
	rel := func(typ, res string) mbRelation {
		r := mbRelation{Type: typ}
		r.URL.Resource = res
		return r
	}
	l := linksFromRelations([]mbRelation{
		rel("free streaming", "https://open.spotify.com/artist/x"), // não é YouTube
		rel("youtube", "https://www.youtube.com/channel/UCxyz"),
		rel("official homepage", "https://www.facebook.com/artista"), // rede social
		rel("official homepage", "https://artista.com.br/"),
		rel("wikidata", "https://www.wikidata.org/wiki/Q123"),
		rel("wikidata", "https://www.wikidata.org/wiki/Property:P18"),
	})
	if l.YouTube != "https://www.youtube.com/channel/UCxyz" {
		t.Errorf("YouTube = %q", l.YouTube)
	}
	if l.Official != "https://artista.com.br/" {
		t.Errorf("Official = %q", l.Official)
	}
	if l.WikidataID != "Q123" {
		t.Errorf("WikidataID = %q", l.WikidataID)
	}
}

func TestArtistNewsFilter(t *testing.T) {
	duo := artistNewsFilter("Jorge & Mateus")
	if !duo("Jorge e Mateus anunciam pausa na carreira") {
		t.Error("manchete com o nome da dupla deveria passar")
	}
	if duo("Jorge Amado e Mateus Solano em novela") {
		t.Error("manchete sem o nome completo não pode passar")
	}

	single := artistNewsFilter("Daniel")
	if single("Daniel é preso por roubo em São Paulo") {
		t.Error("nome de uma palavra sem contexto musical não pode passar")
	}
	if !single("Cantor Daniel faz show em Brotas") {
		t.Error("nome de uma palavra com contexto musical deveria passar")
	}
	// Casos reais que passavam antes: homônimos com sobrenome.
	for _, h := range []string{
		"Festival Nadando com Daniel Dias reúne paratletas em Curitiba",
		"OS DESAFIOS PARA 2027 – Daniel Vilela reforça parceria com municípios",
		"Daniel Vilela faz show de prêmios para prefeitos",
	} {
		if single(h) {
			t.Errorf("homônimo não pode passar: %q", h)
		}
	}
	leo := artistNewsFilter("Leonardo")
	if leo("Eduardo Pelizzari retoma parceria com o diretor Leonardo Miranda, desta vez no cinema") {
		t.Error("Leonardo Miranda não é o cantor")
	}
	if !leo("Avião de R$ 30 milhões de Leonardo atola e cantor dispara") {
		t.Error("manchete do cantor Leonardo deveria passar")
	}
}

func TestSongNewsFilter(t *testing.T) {
	f := songNewsFilter("Marília Mendonça", "Supera (Ao Vivo)")
	if !f("Supera, de Marília Mendonça, bate recorde") {
		t.Error("manchete com artista e título deveria passar")
	}
	if f("Marília Mendonça é homenageada") || f("Brasil supera meta de vacinação") {
		t.Error("sem artista E título a manchete não pode passar")
	}
}

func TestParseNewsRSS(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rss := `<?xml version="1.0"?><rss><channel>
<item><title>Jorge e Mateus anunciam turnê - G1</title><link>https://news.google.com/a</link><pubDate>Mon, 30 Nov 2026 10:00:00 GMT</pubDate><source url="https://g1.globo.com">G1</source></item>
<item><title>Jorge e Mateus anunciam turnê - G1</title><link>https://news.google.com/dup</link><pubDate>Mon, 30 Nov 2026 10:00:00 GMT</pubDate><source url="https://g1.globo.com">G1</source></item>
<item><title>Outra pessoa qualquer - Jorge e Mateus FC</title><link>https://news.google.com/b</link><pubDate>Mon, 30 Nov 2026 10:00:00 GMT</pubDate><source url="https://x">Jorge e Mateus FC</source></item>
<item><title>Jorge e Mateus em 2020</title><link>https://news.google.com/c</link><pubDate>Mon, 30 Nov 2020 10:00:00 GMT</pubDate><source url="https://x">X</source></item>
<item><title>Jorge e Mateus no Instagram</title><link>https://news.google.com/d</link><pubDate>Mon, 30 Nov 2026 10:00:00 GMT</pubDate><source url="https://instagram.com">Instagram</source></item>
<item><title>Jorge e Mateus link ruim</title><link>javascript:alert(1)</link><pubDate>Mon, 30 Nov 2026 10:00:00 GMT</pubDate></item>
</channel></rss>`
	items, err := parseNewsRSS(strings.NewReader(rss), artistNewsFilter("Jorge & Mateus"), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("esperava 1 notícia, veio %d: %+v", len(items), items)
	}
	if items[0].Title != "Jorge e Mateus anunciam turnê" || items[0].Source != "G1" {
		t.Errorf("notícia inesperada: %+v", items[0])
	}
}
