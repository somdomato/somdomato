package musicinfo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// userAgent identifica o bot nas APIs públicas (Wikimedia recusa
// requisições sem um User-Agent identificável) — mesmo usado em artistcover.
const userAgent = "SomDoMatoBot/1.0 (+https://somdomato.com)"

// MusicBrainz é o acesso ao MusicBrainz compartilhado com a busca de capas
// (artistcover.Resolver): mesmo rate limit por processo e a mesma
// confirmação de artista pelas músicas do catálogo.
type MusicBrainz interface {
	VerifiedArtistMBID(ctx context.Context, artistName string) (string, error)
	MusicBrainzGet(ctx context.Context, url string, out any) error
}

// Links são os links externos verificados de um artista ou música; campos
// vazios = não encontrado.
type Links struct {
	MBID       string
	WikidataID string
	Official   string
	Wikipedia  string
	YouTube    string
}

func (l Links) Empty() bool { return l.Official == "" && l.Wikipedia == "" && l.YouTube == "" }

// merge preenche só o que ainda falta em l — a primeira fonte (a mais
// direta) sempre prevalece.
func (l *Links) merge(o Links) {
	if l.WikidataID == "" {
		l.WikidataID = o.WikidataID
	}
	if l.Official == "" {
		l.Official = o.Official
	}
	if l.Wikipedia == "" {
		l.Wikipedia = o.Wikipedia
	}
	if l.YouTube == "" {
		l.YouTube = o.YouTube
	}
}

type mbRelation struct {
	Type string `json:"type"`
	URL  struct {
		Resource string `json:"resource"`
	} `json:"url"`
	Work *struct {
		ID string `json:"id"`
	} `json:"work"`
}

// linksFromRelations lê as relações de URL de uma entidade do MusicBrainz.
// O tipo da relação define o campo, e o domínio ainda é conferido — uma
// relação "youtube" que não aponte para o YouTube é ignorada.
func linksFromRelations(rels []mbRelation) Links {
	var l Links
	for _, rel := range rels {
		res := rel.URL.Resource
		switch rel.Type {
		case "official homepage":
			if l.Official == "" {
				l.Official = officialURL(res)
			}
		case "wikidata":
			if l.WikidataID == "" {
				l.WikidataID = wikidataIDFromURL(res)
			}
		case "wikipedia":
			if l.Wikipedia == "" {
				l.Wikipedia = wikipediaURL(res)
			}
		case "youtube", "video channel", "free streaming", "streaming":
			if l.YouTube == "" {
				l.YouTube = youtubeURL(res)
			}
		}
	}
	return l
}

func wikidataIDFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), "wikidata.org") {
		return ""
	}
	id := u.Path[strings.LastIndex(u.Path, "/")+1:]
	if len(id) < 2 || id[0] != 'Q' {
		return ""
	}
	for _, c := range id[1:] {
		if c < '0' || c > '9' {
			return ""
		}
	}
	return id
}

func mbURL(path string, query url.Values) string {
	query.Set("fmt", "json")
	u := url.URL{Scheme: "https", Host: "musicbrainz.org", Path: "/ws/2/" + path, RawQuery: query.Encode()}
	return u.String()
}

func mbQuote(s string) string {
	s = strings.NewReplacer(`"`, " ", `\`, " ").Replace(s)
	return `"` + strings.Join(strings.Fields(s), " ") + `"`
}

// artistLinks lê as relações de URL do artista (já confirmado) no
// MusicBrainz e completa com o Wikidata ligado a ele.
func (s *Service) artistLinks(ctx context.Context, mbid string) (Links, error) {
	var data struct {
		Relations []mbRelation `json:"relations"`
	}
	if err := s.mb.MusicBrainzGet(ctx, mbURL("artist/"+url.PathEscape(mbid), url.Values{"inc": {"url-rels"}}), &data); err != nil {
		return Links{}, err
	}
	links := linksFromRelations(data.Relations)
	links.MBID = mbid
	if links.WikidataID != "" {
		wd, err := s.wikidataLinks(ctx, links.WikidataID)
		if err != nil {
			return links, err
		}
		links.merge(wd)
	}
	return links, nil
}

// songLinks procura a gravação de title entre as do artista artistMBID
// (busca restrita ao MBID, nunca pelo nome) e só aceita as de título base
// igual. Dela vêm o YouTube; da obra (work) e do Wikidata da obra vêm
// Wikipedia e site oficial.
func (s *Service) songLinks(ctx context.Context, artistMBID, title string) (Links, error) {
	want := baseTitle(title)
	if want == "" {
		return Links{}, nil
	}
	var search struct {
		Recordings []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"recordings"`
	}
	q := "recording:" + mbQuote(title) + " AND arid:" + artistMBID
	if err := s.mb.MusicBrainzGet(ctx, mbURL("recording/", url.Values{"query": {q}, "limit": {"15"}}), &search); err != nil {
		return Links{}, err
	}

	var links Links
	checked := 0
	seenWorks := map[string]bool{}
	for _, rec := range search.Recordings {
		if baseTitle(rec.Title) != want {
			continue
		}
		if checked == 3 {
			break
		}
		checked++
		if links.MBID == "" {
			links.MBID = rec.ID
		}

		var detail struct {
			Relations []mbRelation `json:"relations"`
		}
		if err := s.mb.MusicBrainzGet(ctx, mbURL("recording/"+url.PathEscape(rec.ID), url.Values{"inc": {"url-rels work-rels"}}), &detail); err != nil {
			return links, err
		}
		links.merge(linksFromRelations(detail.Relations))

		for _, rel := range detail.Relations {
			if rel.Work == nil || rel.Work.ID == "" || seenWorks[rel.Work.ID] {
				continue
			}
			seenWorks[rel.Work.ID] = true
			var work struct {
				Title     string       `json:"title"`
				Relations []mbRelation `json:"relations"`
			}
			if err := s.mb.MusicBrainzGet(ctx, mbURL("work/"+url.PathEscape(rel.Work.ID), url.Values{"inc": {"url-rels"}}), &work); err != nil {
				return links, err
			}
			if baseTitle(work.Title) != want {
				continue // obra de outro nome (medley, citação) — não é esta música
			}
			links.merge(linksFromRelations(work.Relations))
		}
		if links.WikidataID != "" && links.Wikipedia != "" && links.YouTube != "" {
			break
		}
	}

	if links.WikidataID != "" {
		wd, err := s.wikidataLinks(ctx, links.WikidataID)
		if err != nil {
			return links, err
		}
		links.merge(wd)
	}
	return links, nil
}

// wikidataLinks lê da entidade qid o artigo da Wikipedia (português, senão
// inglês), o site oficial (P856), o canal do YouTube (P2397) e o vídeo do
// YouTube (P1651, usado em músicas).
func (s *Service) wikidataLinks(ctx context.Context, qid string) (Links, error) {
	reqURL := "https://www.wikidata.org/wiki/Special:EntityData/" + url.PathEscape(qid) + ".json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return Links{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.http.Do(req)
	if err != nil {
		return Links{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Links{}, fmt.Errorf("wikidata respondeu %d", resp.StatusCode)
	}

	type claim struct {
		Rank     string `json:"rank"`
		Mainsnak struct {
			Datavalue struct {
				Value json.RawMessage `json:"value"`
			} `json:"datavalue"`
		} `json:"mainsnak"`
	}
	var data struct {
		Entities map[string]struct {
			Sitelinks map[string]struct {
				Title string `json:"title"`
				URL   string `json:"url"`
			} `json:"sitelinks"`
			Claims map[string][]claim `json:"claims"`
		} `json:"entities"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return Links{}, err
	}
	entity, ok := data.Entities[qid]
	if !ok {
		return Links{}, nil
	}

	firstString := func(prop string) string {
		for _, c := range entity.Claims[prop] {
			if c.Rank == "deprecated" {
				continue
			}
			var v string
			if json.Unmarshal(c.Mainsnak.Datavalue.Value, &v) == nil && v != "" {
				return v
			}
		}
		return ""
	}

	links := Links{WikidataID: qid}
	for _, site := range []string{"ptwiki", "enwiki"} {
		sl, ok := entity.Sitelinks[site]
		if !ok || sl.Title == "" {
			continue
		}
		raw := sl.URL
		if raw == "" {
			lang := strings.TrimSuffix(site, "wiki")
			raw = "https://" + lang + ".wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(sl.Title, " ", "_"))
		}
		if links.Wikipedia = wikipediaURL(raw); links.Wikipedia != "" {
			break
		}
	}
	links.Official = officialURL(firstString("P856"))
	if id := firstString("P2397"); validYouTubeID(id, 24) {
		links.YouTube = "https://www.youtube.com/channel/" + id
	} else if id := firstString("P1651"); validYouTubeID(id, 11) {
		links.YouTube = "https://www.youtube.com/watch?v=" + id
	}
	return links, nil
}

// validYouTubeID confere o formato dos ids do YouTube (canal: 24
// caracteres começando com "UC"; vídeo: 11) — só caracteres seguros.
func validYouTubeID(id string, length int) bool {
	if len(id) != length || (length == 24 && !strings.HasPrefix(id, "UC")) {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
