// Página pública de uma música (/musicas/{artista}/{musica}): capa grande,
// player de prévia independente da rádio (ver static/js/song-preview.js),
// números da música e as demais faixas do mesmo artista.
package httpserver

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/slug"
	"github.com/somdomato/somdomato/web/templates/components"
	"github.com/somdomato/somdomato/web/templates/pages"
)

// moreSongsLimit é quantas outras músicas do artista aparecem no fim da
// página da música.
const moreSongsLimit = 12

// artistSongItems converte as músicas de um artista (na ordem de
// songs.Store.ListByArtist) em itens de lista já com a URL da página de
// cada uma — os slugs precisam ser calculados sobre a lista inteira para
// desambiguar títulos repetidos (ver slug.SongSlugs).
func artistSongItems(artist string, list []models.Song) []components.SongListItem {
	ids := make([]int64, len(list))
	titles := make([]string, len(list))
	for i, s := range list {
		ids[i], titles[i] = s.ID, s.Title
	}
	slugs := slug.SongSlugs(ids, titles)
	items := make([]components.SongListItem, len(list))
	for i, s := range list {
		items[i] = components.SongListItem{
			ID: s.ID, Title: s.Title, Artist: s.Artist, Cover: s.Cover,
			Path: slug.SongPath(artist, slugs[i]),
		}
	}
	return items
}

// resolveArtistCover devolve a capa do artista (a customizada/resolvida em
// artist_covers, se houver; senão fallback) e se ela foi definida à mão.
func resolveArtistCover(ctx context.Context, app *App, artist, fallback string) (string, bool) {
	row, err := app.ArtistCovers.Get(ctx, artist)
	if err != nil {
		app.Log.Error("buscando capa do artista", "error", err)
		return fallback, false
	}
	if row == nil {
		return fallback, false
	}
	if row.CoverPath != nil && *row.CoverPath != "" {
		return *row.CoverPath, row.IsManual
	}
	return fallback, row.IsManual
}

// handleLegacySongRedirect manda o endereço antigo da página da música
// (/artistas/{artista}/{musica}) para o atual (/musicas/{artista}/{musica}),
// para não quebrar links já compartilhados ou indexados.
func handleLegacySongRedirect(w http.ResponseWriter, r *http.Request) {
	target := "/musicas/" + strings.TrimPrefix(r.URL.EscapedPath(), "/artistas/")
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusMovedPermanently)
}

func handleSongDetail(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		param := r.PathValue("song")
		artist, ok := resolveArtistSlugFor(app, w, r, func(a string) string {
			return slug.SongPath(a, url.PathEscape(param))
		})
		if !ok {
			return
		}

		songList, err := app.Songs.ListByArtist(r.Context(), artist)
		if err != nil {
			app.Log.Error("listando músicas do artista", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		items := artistSongItems(artist, songList)

		idx := -1
		for i, it := range items {
			if it.Path == slug.SongPath(artist, param) {
				idx = i
				break
			}
		}
		if idx < 0 {
			// Slug fora do formato canônico (maiúsculas, acentos) ou um id
			// numérico de uma música do artista -> redireciona para a URL
			// canônica em vez de responder 404.
			wanted := slug.SongPath(artist, slug.Make(param))
			id, idErr := strconv.ParseInt(param, 10, 64)
			for _, it := range items {
				if it.Path == wanted || (idErr == nil && it.ID == id) {
					http.Redirect(w, r, it.Path, http.StatusMovedPermanently)
					return
				}
			}
			// Slug antigo, em que o "&" do título era descartado.
			for i, sg := range songList {
				if slug.Legacy(sg.Title) == param {
					http.Redirect(w, r, items[i].Path, http.StatusMovedPermanently)
					return
				}
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_ = pages.NotFound().Render(r.Context(), w)
			return
		}

		trackPageView(app, w, r, r.URL.Path)
		song := songList[idx]
		item := items[idx]

		playCount := 0
		if counts, err := app.Songs.PlayCounts(r.Context(), []int64{song.ID}); err != nil {
			app.Log.Error("contando execuções da música", "error", err)
		} else {
			playCount = counts[song.ID]
		}

		more := make([]components.SongListItem, 0, moreSongsLimit)
		// Começa logo depois da música atual e dá a volta na lista, para que
		// "Mais do artista" mude de uma página para a outra em vez de mostrar
		// sempre as primeiras faixas em ordem alfabética.
		for k := 1; k < len(items) && len(more) < moreSongsLimit; k++ {
			more = append(more, items[(idx+k)%len(items)])
		}

		artistCover, _ := resolveArtistCover(r.Context(), app, artist, song.Cover)

		album := ""
		if song.Album != nil {
			album = *song.Album
		}

		songLyrics, err := app.Lyrics.Get(r.Context(), song.ID)
		if err != nil {
			app.Log.Error("buscando letra da música", "error", err, "song_id", song.ID)
		}

		token := ensureCSRFCookie(w, r)
		render(w, pages.SongDetail(pages.SongDetailData{
			Song:            item,
			Album:           album,
			Genre:           config.Genre(song.Genre).Label(),
			RequestsCount:   song.RequestsCount,
			LikesCount:      song.LikesCount,
			PlayCount:       playCount,
			ArtistCover:     artistCover,
			ArtistSongCount: len(items),
			MoreSongs:       more,
			InfoURL:         songInfoURL(song.ID),
			Lyrics:          lyricsView(songLyrics),
			Player:          buildPlayerData(r.Context(), app, config.DefaultGenre),
			CSRFToken:       token,
			IsAdmin:         isAdminRequest(app, r),
		}))
	}
}
