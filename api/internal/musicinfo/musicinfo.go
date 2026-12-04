// Package musicinfo reúne os links externos (site oficial, Wikipedia,
// YouTube) e as notícias mostrados nas páginas de artista e de música.
//
// A regra principal é nunca mostrar um link de outra pessoa ou de outra
// música. Por isso só se aceita o que vem de uma cadeia verificada:
//
//  1. o artista é localizado no MusicBrainz e confirmado pelas músicas do
//     acervo (artistcover.Resolver.VerifiedArtistMBID) — sem confirmação,
//     não há links;
//  2. os links saem das relações que o próprio MusicBrainz mantém para esse
//     artista (ou para a gravação/obra, buscada só entre as gravações desse
//     MBID e com o mesmo título base) e da entidade do Wikidata ligada a ele;
//  3. cada URL ainda é conferida pelo domínio esperado (ver match.go).
//
// Notícias vêm do Google Notícias e só entram as manchetes que citam o nome
// completo do artista (e, na música, também o título) — ver news.go.
//
// Tudo fica em cache no banco (artist_info/song_info) e só é renovado
// quando vence: as páginas carregam esse bloco depois (htmx, hx-trigger
// "load"), então uma consulta lenta às APIs nunca atrasa a página.
package musicinfo

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"
)

const (
	linksFoundTTL    = 30 * 24 * time.Hour
	linksNotFoundTTL = 7 * 24 * time.Hour
	newsTTL          = 6 * time.Hour
	// errorRetry é a espera depois de uma falha de rede/API: o que já
	// estava em cache continua valendo até lá.
	errorRetry = time.Hour
	// refreshTimeout limita uma renovação completa (o MusicBrainz aceita
	// ~1 requisição/s, e uma música pode precisar de várias).
	refreshTimeout = 45 * time.Second
)

// Info é o que as páginas exibem.
type Info struct {
	Links
	News []NewsItem
}

func (i Info) Empty() bool { return i.Links.Empty() && len(i.News) == 0 }

type Service struct {
	mb    MusicBrainz
	store *store
	http  *http.Client
	log   *slog.Logger
	group singleflight.Group
}

func New(pool *pgxpool.Pool, mb MusicBrainz, log *slog.Logger) *Service {
	return &Service{
		mb:    mb,
		store: &store{pool: pool},
		http:  &http.Client{Timeout: 10 * time.Second},
		log:   log,
	}
}

func toInfo(c *cached) Info {
	if c == nil {
		return Info{}
	}
	return Info{Links: c.Links, News: c.News}
}

func expiresIn(d time.Duration) *time.Time {
	t := time.Now().Add(d)
	return &t
}

// ArtistInfo devolve os links e notícias do artista, renovando o cache se
// tiver vencido. Erros nas APIs externas só são logados: devolve o que
// houver em cache.
func (s *Service) ArtistInfo(ctx context.Context, artist string) Info {
	c, err := s.store.getArtist(ctx, artist)
	if err != nil {
		s.log.Error("musicinfo: lendo cache do artista", "artist", artist, "error", err)
		return Info{}
	}
	now := time.Now()
	if !c.linksStale(now) && !c.newsStale(now) {
		return toInfo(c)
	}
	return toInfo(s.refresh(ctx, "artist:"+artist, c, func(bg context.Context) *cached {
		return s.refreshArtist(bg, artist, true)
	}))
}

// SongInfo é o ArtistInfo de uma música. Os links dependem do artista
// confirmado (os do artista são renovados antes, se preciso).
func (s *Service) SongInfo(ctx context.Context, songID int64, artist, title string) Info {
	c, err := s.store.getSong(ctx, songID)
	if err != nil {
		s.log.Error("musicinfo: lendo cache da música", "song_id", songID, "error", err)
		return Info{}
	}
	if c != nil && (c.ResolvedTitle != title || c.ResolvedArtist != artist) {
		c = nil // a música foi editada depois da busca: o cache não vale mais
	}
	now := time.Now()
	if !c.linksStale(now) && !c.newsStale(now) {
		return toInfo(c)
	}
	return toInfo(s.refresh(ctx, "song:"+strconv.FormatInt(songID, 10)+":"+artist+":"+title, c, func(bg context.Context) *cached {
		return s.refreshSong(bg, songID, artist, title)
	}))
}

// refresh roda fn uma vez por chave mesmo com várias páginas pedindo ao
// mesmo tempo, num contexto próprio (a busca termina e grava o cache mesmo
// se o visitante sair). Quem espera desiste quando o próprio ctx vence e
// fica com o cache antigo.
func (s *Service) refresh(ctx context.Context, key string, old *cached, fn func(context.Context) *cached) *cached {
	ch := s.group.DoChan(key, func() (any, error) {
		bg, cancel := context.WithTimeout(context.Background(), refreshTimeout)
		defer cancel()
		return fn(bg), nil
	})
	select {
	case res := <-ch:
		if c, ok := res.Val.(*cached); ok && c != nil {
			return c
		}
		return old
	case <-ctx.Done():
		return old
	}
}

// refreshArtist renova o que estiver vencido no cache do artista e grava.
// withNews=false é usado pela página da música, que só precisa do MBID.
func (s *Service) refreshArtist(ctx context.Context, artist string, withNews bool) *cached {
	c, err := s.store.getArtist(ctx, artist)
	if err != nil {
		s.log.Error("musicinfo: lendo cache do artista", "artist", artist, "error", err)
		return nil
	}
	if c == nil {
		c = &cached{}
	}
	now := time.Now()
	changed := false

	if c.linksStale(now) {
		changed = true
		mbid, err := s.mb.VerifiedArtistMBID(ctx, artist)
		switch {
		case err != nil:
			s.log.Warn("musicinfo: confirmando artista no musicbrainz", "artist", artist, "error", err)
			c.LinksExpires = expiresIn(errorRetry)
		case mbid == "":
			c.Links = Links{}
			c.LinksExpires = expiresIn(linksNotFoundTTL)
		default:
			links, err := s.artistLinks(ctx, mbid)
			if err != nil {
				s.log.Warn("musicinfo: links do artista", "artist", artist, "error", err)
				c.LinksExpires = expiresIn(errorRetry)
				if c.MBID != mbid {
					c.Links = links // parcial, mas do artista certo
				}
			} else {
				c.Links = links
				c.LinksExpires = expiresIn(linksFoundTTL)
			}
		}
	}

	if withNews && c.newsStale(now) {
		changed = true
		news, err := s.fetchNews(ctx, mbQuote(artist), artistNewsFilter(artist))
		if err != nil {
			s.log.Warn("musicinfo: notícias do artista", "artist", artist, "error", err)
			c.NewsExpires = expiresIn(errorRetry)
		} else {
			c.News = news
			c.NewsExpires = expiresIn(newsTTL)
		}
	}

	if changed {
		if err := s.store.putArtist(ctx, artist, c); err != nil {
			s.log.Error("musicinfo: gravando cache do artista", "artist", artist, "error", err)
		}
	}
	return c
}

func (s *Service) refreshSong(ctx context.Context, songID int64, artist, title string) *cached {
	c, err := s.store.getSong(ctx, songID)
	if err != nil {
		s.log.Error("musicinfo: lendo cache da música", "song_id", songID, "error", err)
		return nil
	}
	if c == nil || c.ResolvedTitle != title || c.ResolvedArtist != artist {
		c = &cached{}
	}
	c.ResolvedTitle, c.ResolvedArtist = title, artist
	now := time.Now()

	if c.linksStale(now) {
		a := s.refreshArtistLinks(ctx, artist)
		switch {
		case a == nil:
			c.LinksExpires = expiresIn(errorRetry)
		case a.MBID == "":
			c.Links = Links{}
			// Acompanha o artista: quando ele for confirmado, a música tenta de novo.
			c.LinksExpires = a.LinksExpires
			if c.LinksExpires == nil || now.After(*c.LinksExpires) {
				c.LinksExpires = expiresIn(errorRetry)
			}
		default:
			links, err := s.songLinks(ctx, a.MBID, title)
			if err != nil {
				s.log.Warn("musicinfo: links da música", "song_id", songID, "error", err)
				c.LinksExpires = expiresIn(errorRetry)
				if !links.Empty() {
					c.Links = links
				}
			} else {
				c.Links = links
				if links.Empty() {
					c.LinksExpires = expiresIn(linksNotFoundTTL)
				} else {
					c.LinksExpires = expiresIn(linksFoundTTL)
				}
			}
		}
	}

	if c.newsStale(now) {
		base := parenRe.ReplaceAllString(title, "")
		if len(baseTitle(title)) < 3 {
			c.News = nil // título curto demais para filtrar com segurança
			c.NewsExpires = expiresIn(linksNotFoundTTL)
		} else if news, err := s.fetchNews(ctx, mbQuote(base)+" "+mbQuote(artist), songNewsFilter(artist, title)); err != nil {
			s.log.Warn("musicinfo: notícias da música", "song_id", songID, "error", err)
			c.NewsExpires = expiresIn(errorRetry)
		} else {
			c.News = news
			c.NewsExpires = expiresIn(newsTTL)
		}
	}

	if err := s.store.putSong(ctx, songID, c); err != nil {
		s.log.Error("musicinfo: gravando cache da música", "song_id", songID, "error", err)
	}
	return c
}

// refreshArtistLinks devolve o cache do artista com os links em dia,
// passando pelo mesmo singleflight da página do artista.
func (s *Service) refreshArtistLinks(ctx context.Context, artist string) *cached {
	c, err := s.store.getArtist(ctx, artist)
	if err != nil {
		s.log.Error("musicinfo: lendo cache do artista", "artist", artist, "error", err)
		return nil
	}
	if !c.linksStale(time.Now()) {
		return c
	}
	return s.refresh(ctx, "artist-links:"+artist, c, func(bg context.Context) *cached {
		return s.refreshArtist(bg, artist, false)
	})
}
