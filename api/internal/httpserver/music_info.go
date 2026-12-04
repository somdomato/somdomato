// Fragmentos de "Na internet"/"Notícias" das páginas de artista e música:
// carregados pelo htmx depois da página (ver
// components.ExternalInfoPlaceholder), porque a primeira busca nas APIs
// externas pode levar alguns segundos. O conteúdo vem de
// internal/musicinfo, que só aceita links verificados e guarda tudo em cache.
package httpserver

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/somdomato/somdomato/api/internal/lyrics"
	"github.com/somdomato/somdomato/api/internal/musicinfo"
	"github.com/somdomato/somdomato/api/slug"
	"github.com/somdomato/somdomato/web/templates/components"
)

// musicInfoLimiter só existe para que ninguém use as rotas para varrer o
// catálogo inteiro e disparar buscas externas em massa — o cache absorve
// a navegação normal.
var musicInfoLimiter = newIPRateLimiter(60, time.Minute)

func registerMusicInfoRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /info/artistas/{artist}", withRateLimit(musicInfoLimiter, handleArtistInfoFragment(app)))
	mux.HandleFunc("GET /info/musicas/{id}", withRateLimit(musicInfoLimiter, handleSongInfoFragment(app)))
}

// artistInfoURL e songInfoURL são as URLs dos fragmentos usadas pelos
// placeholders das páginas.
func artistInfoURL(artist string) string {
	if s := slug.Make(artist); s != "" {
		return "/info/artistas/" + s
	}
	return "/info/artistas/" + url.PathEscape(artist)
}

func songInfoURL(songID int64) string {
	return "/info/musicas/" + strconv.FormatInt(songID, 10)
}

func externalInfoView(info musicinfo.Info, subject string) components.ExternalInfo {
	out := components.ExternalInfo{
		Subject: subject, Official: info.Official, Wikipedia: info.Wikipedia, YouTube: info.YouTube,
	}
	for _, n := range info.News {
		out.News = append(out.News, components.NewsView{Title: n.Title, URL: n.URL, Source: n.Source, Published: n.Published})
	}
	return out
}

// renderInfoFragment não deixa o navegador/proxy guardar o fragmento por
// muito tempo: o cache que vale é o do banco.
func renderInfoFragment(w http.ResponseWriter, info components.ExternalInfo) {
	w.Header().Set("Cache-Control", "private, max-age=300")
	render(w, components.ExternalInfoPanel(info))
}

func handleArtistInfoFragment(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		param := r.PathValue("artist")
		artists, err := app.Songs.ListArtists(r.Context())
		if err != nil {
			app.Log.Error("listando artistas", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		// Só artistas do acervo: nada de buscar nomes arbitrários lá fora.
		wanted := slug.Make(param)
		artist := ""
		for _, a := range artists {
			if a == param || (wanted != "" && slug.Make(a) == wanted) {
				artist = a
				break
			}
		}
		if artist == "" {
			http.NotFound(w, r)
			return
		}
		info := app.MusicInfo.ArtistInfo(r.Context(), artist)
		renderInfoFragment(w, externalInfoView(info, "do artista"))
	}
}

func handleSongInfoFragment(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil {
			app.Log.Error("buscando música", "error", err, "song_id", id)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		if song == nil {
			http.NotFound(w, r)
			return
		}
		info := app.MusicInfo.SongInfo(r.Context(), song.ID, song.Artist, song.Title)
		renderInfoFragment(w, externalInfoView(info, "da música"))
	}
}

// lyricsView converte a letra guardada (se houver) para exibição. A URL da
// fonte só passa se for http(s).
func lyricsView(l *lyrics.Lyrics) *components.LyricsView {
	if l == nil {
		return nil
	}
	v := &components.LyricsView{Lines: l.Lines(), Source: l.Source}
	if u, err := url.Parse(l.SourceURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		v.SourceURL = u.String()
	}
	return v
}
