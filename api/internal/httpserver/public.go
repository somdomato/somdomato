// Páginas públicas HTMX: home (player), pedidos e artistas — porta de
// src/app/page.tsx, src/app/pedidos/page.tsx e src/app/artistas/page.tsx.
package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/banners"
	"github.com/somdomato/somdomato/api/internal/cover"
	"github.com/somdomato/somdomato/api/internal/rotation"
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
	"github.com/somdomato/somdomato/api/slug"
	"github.com/somdomato/somdomato/web/templates/components"
	"github.com/somdomato/somdomato/web/templates/pages"
)

var publicRequestLimiter = newIPRateLimiter(10, time.Minute)
var songVoteLimiter = newIPRateLimiter(20, time.Minute)

func registerPublicRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /{$}", handleHome(app))
	mux.HandleFunc("GET /pedidos", handlePedidos(app))
	mux.HandleFunc("GET /pedidos/modal", handlePedidosModal(app))
	mux.HandleFunc("GET /pedidos/buscar", handlePedidosBuscar(app))
	mux.HandleFunc("POST /pedidos/solicitar", withRateLimit(publicRequestLimiter, requireCSRF(handlePedidosSolicitar(app))))
	mux.HandleFunc("GET /artistas", handleArtistas(app))
	mux.HandleFunc("GET /artistas/{artist}", handleArtistDetail(app))
	mux.HandleFunc("GET /musicas/{artist}/{song}", handleSongDetail(app))
	mux.HandleFunc("GET /artistas/{artist}/{song}", handleLegacySongRedirect)
	mux.HandleFunc("GET /api/now-playing", handleNowPlayingAPI(app))
	mux.HandleFunc("GET /api/songs/{id}/votes", handleSongVotesGet(app))
	mux.HandleFunc("POST /api/songs/{id}/votes", withRateLimit(songVoteLimiter, requireCSRFHeader(handleSongVotesPost(app))))
}

// isAdminRequest indica se a sessão atual pertence a um papel com acesso
// ao painel /admin — usado para exibir o link no menu público.
func isAdminRequest(app *App, r *http.Request) bool {
	claims := claimsFromRequest(app, r)
	return claims != nil && rbac.IsAdminRole(claims.Role)
}

func genreFromQuery(r *http.Request) config.Genre {
	g := r.URL.Query().Get("genre")
	if g == "" || !config.IsValidGenre(g) {
		return config.DefaultGenre
	}
	return config.Genre(g)
}

func handleHome(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		genre := genreFromQuery(r)
		trackPageView(app, w, r, r.URL.Path)
		// Garante o cookie sdm_csrf mesmo em quem só visita a home — o
		// popover de curtir/descurtir do player precisa dele (ver
		// requireCSRFHeader) e a home costuma ser a primeira página visitada.
		ensureCSRFCookie(w, r)

		last, _ := fetchRecentlyPlayed(ctx, app, string(genre), 10)
		queueEntries, err := app.Queue.GetQueue(ctx, string(genre))
		var next []components.SongListItem
		if err == nil {
			next = buildNextSongList(ctx, app, queueEntries)
		}

		topSongs, err := app.Songs.ListTopRequested(ctx, 10)
		var top10 []components.TopRequestItem
		if err == nil {
			top10 = buildTop10List(topSongs)
		} else {
			app.Log.Error("listando top 10 pedidos", "error", err)
		}

		display, err := app.Settings.GetHomeDisplay(ctx)
		if err != nil {
			app.Log.Error("lendo configuração da home", "error", err)
		}

		player := buildPlayerData(ctx, app, genre)
		player.Shared = sharedSong(ctx, app, r, genre)

		// A home é um retrato do instante (tocando agora, últimas, próximas):
		// sem no-store o navegador a reusa, velha, ao restaurar ou reabrir a
		// aba, e as listas ficam erradas até a próxima troca de faixa.
		w.Header().Set("Cache-Control", "no-store")
		render(w, pages.Home(pages.HomeData{
			Player: player, Last: last, Next: next, Top10: top10, IsAdmin: isAdminRequest(app, r),
			Banners: buildBannerSlider(ctx, app, display), ChatEnabled: display.ChatEnabled,
			ChatURL: display.ChatClient.URL(), ChatOpenDefault: display.ChatOpenDefault,
		}))
	}
}

// sharedSong resolve o ?musica=<id> do link compartilhado (ver share.js)
// para as tags OpenGraph descreverem aquela música, com a mesma capa que o
// player mostraria (a do artista, senão a da faixa). nil se ausente/inválido.
func sharedSong(ctx context.Context, app *App, r *http.Request, genre config.Genre) *components.NowPlaying {
	id, err := strconv.ParseInt(r.URL.Query().Get("musica"), 10, 64)
	if err != nil || id <= 0 {
		return nil
	}
	song, err := app.Songs.GetByID(ctx, id)
	if err != nil || song == nil {
		return nil
	}
	coverPath, _ := resolveArtistCover(ctx, app, song.Artist, song.Cover)
	if coverPath == "" {
		coverPath = cover.DefaultCover
	}
	return &components.NowPlaying{ID: song.ID, Title: song.Title, Artist: song.Artist, Cover: coverPath, Genre: string(genre)}
}

// buildBannerSlider monta o slider da home — vazio (não renderiza nada)
// quando está desligado no painel ou não há banners ativos.
func buildBannerSlider(ctx context.Context, app *App, display settings.HomeDisplay) components.BannerSliderData {
	out := components.BannerSliderData{IntervalMs: display.BannerIntervalSeconds * 1000}
	if !display.BannersEnabled {
		return out
	}
	list, err := app.Banners.List(ctx, true)
	if err != nil {
		app.Log.Error("listando banners da home", "error", err)
		return out
	}
	for _, b := range list {
		out.Slides = append(out.Slides, components.BannerSlide{
			URL: b.URL(), Alt: b.Title, Link: b.LinkURL, External: banners.IsExternal(b.LinkURL),
			Width: b.Width, Height: b.Height,
		})
	}
	return out
}

// buildPlayerData monta os dados do player embutido no header — usado em
// toda página pública para que ele persista (via hx-preserve) durante a
// navegação sem parar de tocar.
func buildPlayerData(ctx context.Context, app *App, genre config.Genre) components.PlayerData {
	var now components.NowPlaying
	var currentRow struct {
		SongID int64
		Title  string
		Artist string
		Cover  string
	}
	err := app.Pool.QueryRow(ctx, `
		SELECT s.id, s.title, s.artist, `+cover.FallbackSQL+`
		FROM queue_entries qe
		JOIN songs s ON s.id = qe.song_id
		LEFT JOIN artist_covers ac ON ac.artist_name = s.artist
		WHERE qe.genre = $1 AND qe.status = 'current' LIMIT 1`, string(genre)).
		Scan(&currentRow.SongID, &currentRow.Title, &currentRow.Artist, &currentRow.Cover)
	if err == nil {
		now = components.NowPlaying{ID: currentRow.SongID, Title: currentRow.Title, Artist: currentRow.Artist, Cover: currentRow.Cover, Genre: string(genre)}
	} else {
		now = components.NowPlaying{Title: "Rádio Som do Mato", Artist: "A mais sertaneja", Cover: cover.DefaultCover, Genre: string(genre)}
	}

	options := make([]components.GenreOption, 0, len(config.AllGenres))
	for _, g := range config.AllGenres {
		options = append(options, components.GenreOption{Genre: g, StreamURL: app.Cfg.StreamURL(g)})
	}

	return components.PlayerData{
		Genre: genre, StreamURL: app.Cfg.StreamURL(genre), Now: now, GenreOptions: options,
		Listeners: playerListenerStats(app),
	}
}

// playerListenerStats converte o estado do rastreador de ouvintes para o
// formato do template (web/ não pode importar api/internal).
func playerListenerStats(app *App) components.ListenerStats {
	out := components.ListenerStats{Genres: map[config.Genre]components.GenreListeners{}}
	if app.Listeners == nil {
		return out
	}
	snap := app.Listeners.Current()
	for _, g := range config.AllGenres {
		c := snap.Genre(g)
		out.Genres[g] = components.GenreListeners{Now: c.Now, Peak: c.Peak}
	}
	out.Total, out.TotalPeak = snap.Total, snap.TotalPeak
	return out
}

// handleNowPlayingAPI expõe a música atual e a próxima da fila em JSON —
// usado pelo botão de compartilhar do player para montar o texto/link sem
// depender do fragmento HTML trocado via SSE (que só cobre a faixa atual).
func handleNowPlayingAPI(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		genre := genreFromQuery(r)

		player := buildPlayerData(ctx, app, genre)

		// Casa com a música já lida: se ela trocou entre as duas consultas,
		// não credita o pedido à faixa errada.
		var requested bool
		var requestedBy string
		if err := app.Pool.QueryRow(ctx, `
			SELECT source = 'request', requested_by FROM queue_entries
			WHERE genre = $1 AND status = 'current' AND song_id = $2`, string(genre), player.Now.ID).
			Scan(&requested, &requestedBy); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			app.Log.Error("buscando quem pediu a música", "error", err)
		}

		type songJSON struct {
			ID        int64  `json:"id"`
			Title     string `json:"title"`
			Artist    string `json:"artist"`
			Cover     string `json:"cover"`
			ArtistURL string `json:"artistUrl,omitempty"`
			SongURL   string `json:"songUrl,omitempty"`
			// Só vêm em "now", para o bot do chat anunciar os pedidos.
			Requested   bool   `json:"requested,omitempty"`
			RequestedBy string `json:"requestedBy,omitempty"`
		}
		resp := struct {
			Now  songJSON  `json:"now"`
			Next *songJSON `json:"next"`
		}{
			Now: songJSON{
				ID: player.Now.ID, Title: player.Now.Title, Artist: player.Now.Artist, Cover: player.Now.Cover,
				ArtistURL: player.Now.ArtistURL(), SongURL: player.Now.SongURL(),
				Requested: requested, RequestedBy: requestedBy,
			},
		}

		if queueEntries, err := app.Queue.GetQueue(ctx, string(genre)); err == nil && len(queueEntries) > 0 {
			head := queueEntries[0]
			resp.Next = &songJSON{ID: head.SongID, Title: head.Title, Artist: head.Artist, Cover: head.Cover}
		}

		writeJSON(w, http.StatusOK, resp)
	}
}

type songVoteResponse struct {
	Likes    int `json:"likes"`
	Dislikes int `json:"dislikes"`
	UserVote int `json:"userVote"`
	// Rotation é o peso atual da música (config.RotationType), mostrado no
	// medidor do painel da capa — um voto pode deslocá-lo.
	Rotation string `json:"rotation"`
	// Weight é o peso efetivo no sorteio (rotation.SongWeight): degrau ×
	// multiplicador por votos — cada curtida já o altera, mesmo sem
	// trocar de degrau.
	Weight float64 `json:"weight"`
}

func newSongVoteResponse(likes, dislikes, userVote int, rot string) songVoteResponse {
	weight := rotation.SongWeight(models.Song{Rotation: rot, LikesCount: likes, DislikesCount: dislikes})
	return songVoteResponse{Likes: likes, Dislikes: dislikes, UserVote: userVote, Rotation: rot, Weight: weight}
}

// handleSongVotesGet devolve o placar de curtidas/descurtidas de uma
// música e o voto (se houver) do visitante atual — chamado ao abrir o
// popover/painel de curtir no player, antes de qualquer clique.
func handleSongVotesGet(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		songID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || songID == 0 {
			http.Error(w, "id inválido", http.StatusBadRequest)
			return
		}
		res, err := app.Songs.GetVotes(r.Context(), songID, clientIP(r))
		if err != nil {
			app.Log.Error("buscando votos da música", "error", err, "song_id", songID)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, newSongVoteResponse(res.Likes, res.Dislikes, res.UserVote, string(res.Rotation)))
	}
}

// handleSongVotesPost registra o clique em curtir/descurtir do visitante
// atual (identificado por IP — mesma estratégia usada em uploads). Clicar
// de novo no mesmo voto remove; clicar no oposto troca. O placar resultante
// pode deslocar a rotação da música (ver songs.Store.Vote).
func handleSongVotesPost(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		songID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || songID == 0 {
			http.Error(w, "id inválido", http.StatusBadRequest)
			return
		}
		vote, err := strconv.Atoi(r.URL.Query().Get("vote"))
		if err != nil || (vote != 1 && vote != -1) {
			http.Error(w, "vote inválido (use 1 ou -1)", http.StatusBadRequest)
			return
		}
		res, err := app.Songs.Vote(r.Context(), songID, clientIP(r), vote)
		if err != nil {
			app.Log.Error("registrando voto", "error", err, "song_id", songID)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, newSongVoteResponse(res.Likes, res.Dislikes, res.UserVote, string(res.Rotation)))
	}
}

// buildNextSongList monta os até 10 primeiros itens da fila como
// SongListItem, com Rotation preenchido (ver songs.Store.Rotations) —
// compartilhado entre o render inicial da home e o broadcast SSE de
// "Próximas" (ver broadcastQueueUpdated em internal_radio.go).
func buildNextSongList(ctx context.Context, app *App, queueEntries []models.QueueEntry) []components.SongListItem {
	next := make([]components.SongListItem, 0, 10)
	ids := make([]int64, 0, 10)
	for _, e := range queueEntries {
		if len(next) == 10 {
			break
		}
		next = append(next, components.SongListItem{ID: e.SongID, Title: e.Title, Artist: e.Artist, Cover: e.Cover, IsRequest: e.Source == models.SourceRequest})
		ids = append(ids, e.SongID)
	}

	rotations, err := app.Songs.Rotations(ctx, ids)
	if err != nil {
		app.Log.Error("buscando rotações para 'Próximas'", "error", err)
		return next
	}
	for i := range next {
		next[i].Rotation = rotations[next[i].ID]
	}
	return next
}

// buildTop10List converte o resultado de ListTopRequested para o formato exibido no bloco "Top 10" — compartilhado
// entre o render inicial da home e o broadcast SSE (ver
// broadcastTop10Updated em internal_radio.go).
func buildTop10List(topSongs []models.Song) []components.TopRequestItem {
	top10 := make([]components.TopRequestItem, 0, len(topSongs))
	for _, s := range topSongs {
		top10 = append(top10, components.TopRequestItem{
			SongListItem: components.SongListItem{ID: s.ID, Title: s.Title, Artist: s.Artist, Cover: s.Cover, Rotation: s.Rotation},
			Count:        s.RequestsCount,
		})
	}
	return top10
}

func fetchRecentlyPlayed(ctx context.Context, app *App, genre string, limit int) ([]components.SongListItem, error) {
	rows, err := app.Pool.Query(ctx, `
		SELECT s.id, s.title, s.artist,
		       `+cover.FallbackSQL+`,
		       qe.ended_at, s.rotation
		FROM queue_entries qe
		JOIN songs s ON s.id = qe.song_id
		LEFT JOIN artist_covers ac ON ac.artist_name = s.artist
		WHERE qe.genre = $1 AND qe.status = 'played'
		ORDER BY qe.ended_at DESC LIMIT $2`, genre, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []components.SongListItem
	for rows.Next() {
		var item components.SongListItem
		var endedAt *time.Time
		if err := rows.Scan(&item.ID, &item.Title, &item.Artist, &item.Cover, &endedAt, &item.Rotation); err != nil {
			return nil, err
		}
		if endedAt != nil {
			item.PlayedAt = *endedAt
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func handlePedidos(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trackPageView(app, w, r, r.URL.Path)
		token := ensureCSRFCookie(w, r)
		render(w, pages.Pedidos(pages.PedidosData{
			Player: buildPlayerData(r.Context(), app, config.DefaultGenre), CSRFToken: token, Pending: pendingRequestItems(r.Context(), app), IsAdmin: isAdminRequest(app, r),
		}))
	}
}

// handlePedidosModal devolve só o painel de pedidos (sem layout) para o
// modal aberto pelo menu — rota paralela a GET /pedidos. Conta como visita
// a "/pedidos" nas estatísticas, já que é a mesma funcionalidade.
func handlePedidosModal(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if redirectNonHTMXModal(w, r, "/pedidos") {
			return
		}
		trackPageView(app, w, r, "/pedidos")
		token := ensureCSRFCookie(w, r)
		render(w, components.PedidosPanel(components.PedidosPanelData{
			IDPrefix: "pedidos-modal", CSRFToken: token, Pending: pendingRequestItems(r.Context(), app),
		}))
	}
}

func pendingRequestItems(ctx context.Context, app *App) []components.SongListItem {
	pending, _ := app.Requests.ListPending(ctx)
	var items []components.SongListItem
	for _, p := range pending {
		items = append(items, components.SongListItem{ID: p.Song.ID, Title: p.Song.Title, Artist: p.Song.Artist, Cover: p.Song.Cover})
	}
	return items
}

func handlePedidosBuscar(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		token := csrfTokenFromRequest(r)

		var results []components.SongListItem
		if len(query) >= 2 {
			found, err := app.Songs.Search(r.Context(), query, 20)
			if err != nil {
				app.Log.Error("buscando músicas", "error", err)
			}
			for _, s := range found {
				results = append(results, components.SongListItem{ID: s.ID, Title: s.Title, Artist: s.Artist, Cover: s.Cover})
			}
		}

		if len(results) == 0 && len(query) >= 2 {
			_ = components.SearchNoResults(query).Render(r.Context(), w)
			return
		}

		for _, item := range results {
			_ = components.SearchResultRow(item, token).Render(r.Context(), w)
		}
	}
}

func handlePedidosSolicitar(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		songID := parseFormInt64(r, "song_id")
		if songID == 0 {
			http.Error(w, "song_id inválido", http.StatusBadRequest)
			return
		}

		s := currentSession(app, r)
		skipRepetitionCheck := false
		if claims := s.adminClaims(); claims != nil {
			skipRepetitionCheck = claims.Role == string(rbac.RoleAdmin) || claims.Role == string(rbac.RoleSuperAdmin)
		}

		result, err := app.Requests.Add(r.Context(), songID, s.account(), skipRepetitionCheck)
		toast := requestToast(r.Context(), app, songID)
		if err != nil {
			app.Log.Error("adicionando pedido", "error", err)
			toast.Kind, toast.Title, toast.Message = "error", "Não deu para pedir agora", "Erro ao processar o pedido. Tente de novo em instantes."
			respondToast(w, r, app, toast, false)
			_ = components.RequestFeedback("Erro ao processar o pedido.", false).Render(r.Context(), w)
			return
		}
		if result.Repeated {
			toast.Kind, toast.Title, toast.Message = "error", "Pedido não aceito", result.Message
			respondToast(w, r, app, toast, false)
			_ = components.RequestFeedback(result.Message, false).Render(r.Context(), w)
			return
		}
		// Pedidos só entram na fila do "geral" (ver requests.Store.Add) e
		// somam no ranking global — atualiza "Próximas" e "Top 10" em tempo
		// real em quem estiver com a home aberta.
		broadcastQueueUpdated(app, r.Context(), string(config.GenreGeral))
		broadcastTop10Updated(app, r.Context())
		toast.Kind, toast.Title = "success", "Pedido adicionado à fila!"
		respondToast(w, r, app, toast, true)
		_ = components.RequestFeedback("Pedido adicionado à fila!", true).Render(r.Context(), w)
	}
}

// requestToast prepara o aviso de um pedido com a música (título, artista e
// a mesma capa do player — ver cover.FallbackSQL); Kind/Title ficam a cargo
// do chamador.
func requestToast(ctx context.Context, app *App, songID int64) toastPayload {
	t := toastPayload{Event: toastEventRequest}
	song, err := app.Songs.GetByID(ctx, songID)
	if err != nil || song == nil {
		return t
	}
	t.Message = song.Title + " — " + song.Artist
	t.Cover = song.Cover
	return t
}

func handleArtistas(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trackPageView(app, w, r, r.URL.Path)
		ensureCSRFCookie(w, r)
		artists, err := app.Songs.ListArtistsWithCovers(r.Context())
		if err != nil {
			app.Log.Error("listando artistas", "error", err)
		}
		render(w, pages.Artistas(pages.ArtistasData{
			Player: buildPlayerData(r.Context(), app, config.DefaultGenre), Artists: artists, IsAdmin: isAdminRequest(app, r),
		}))
	}
}

// resolveArtistSlug traduz o {artist} de /artistas/{artist} para o nome real
// do artista. A URL canônica usa o slug (ex.: "Alan & Aladim" ->
// /artistas/alan-e-aladim); links antigos com o nome escapado ou com o slug
// antigo (/artistas/alan-aladim) recebem 301 para o slug. Responde 404 (e devolve ok=false) quando nada bate.
func resolveArtistSlug(app *App, w http.ResponseWriter, r *http.Request) (string, bool) {
	return resolveArtistSlugFor(app, w, r, slug.ArtistPath)
}

// resolveArtistSlugFor é o resolveArtistSlug para qualquer rota com {artist}
// (ex.: a página da música): pathFor monta, a partir do nome do artista, a
// URL canônica (já escapada) usada nos redirects.
func resolveArtistSlugFor(app *App, w http.ResponseWriter, r *http.Request, pathFor func(artist string) string) (string, bool) {
	param := r.PathValue("artist")
	artists, err := app.Songs.ListArtists(r.Context())
	if err != nil {
		app.Log.Error("listando artistas", "error", err)
		http.Error(w, "erro interno", http.StatusInternalServerError)
		return "", false
	}

	wanted := slug.Make(param)
	var bySlug, byLegacy string
	for _, a := range artists {
		if a == param {
			if canonical := pathFor(a); canonical != r.URL.EscapedPath() {
				target := canonical
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusMovedPermanently)
				return "", false
			}
			if bySlug != "" {
				// Outra grafia do mesmo slug veio antes: ela é a canônica
				// (ver songs.Store.ListArtists).
				return bySlug, true
			}
			return a, true
		}
		if bySlug == "" && wanted != "" && slug.Make(a) == wanted {
			bySlug = a
		}
		if byLegacy == "" && param != "" && slug.Legacy(a) == param {
			byLegacy = a
		}
	}
	if bySlug == "" && byLegacy != "" {
		// Slug antigo, sem o "e" no lugar do "&" (ex.: /artistas/clayton-romario).
		http.Redirect(w, r, pathFor(byLegacy), http.StatusMovedPermanently)
		return "", false
	}
	if bySlug != "" {
		if param != wanted {
			// Slug fora do formato canônico (ex.: maiúsculas) -> normaliza.
			http.Redirect(w, r, pathFor(bySlug), http.StatusMovedPermanently)
			return "", false
		}
		return bySlug, true
	}

	setHTMLHeaders(w)
	w.WriteHeader(http.StatusNotFound)
	_ = pages.NotFound().Render(r.Context(), w)
	return "", false
}

func handleArtistDetail(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		artist, ok := resolveArtistSlug(app, w, r)
		if !ok {
			return
		}
		trackPageView(app, w, r, r.URL.Path)
		songList, err := app.Songs.ListByArtist(r.Context(), artist)
		if err != nil {
			app.Log.Error("listando músicas do artista", "error", err)
		}
		items := artistSongItems(artist, songList)

		fallback := cover.DefaultCover
		if len(items) > 0 {
			fallback = items[0].Cover
		}
		artistCover, isManualCover := resolveArtistCover(r.Context(), app, artist, fallback)

		isAdmin := isAdminRequest(app, r)
		var coverState pages.ArtistCoverState
		var notice pages.ArtistEditNotice
		editOpen := false
		if isAdmin {
			coverState = artistCoverState(r, app, artist)
			if code := r.URL.Query().Get("editar"); code != "" {
				editOpen = true
				notice = artistEditNotices[code]
				// O ?editar=... só serve pra esta renderização (painel aberto +
				// mensagem): a barra de endereço fica com a URL limpa.
				if isHXRequest(r) {
					w.Header().Set("HX-Replace-Url", slug.ArtistPath(artist))
				}
			}
		}

		token := ensureCSRFCookie(w, r)
		render(w, pages.ArtistDetail(pages.ArtistDetailData{
			Artist: artist, Songs: items, Cover: artistCover, IsManualCover: isManualCover,
			Player:     buildPlayerData(r.Context(), app, config.DefaultGenre),
			CSRFToken:  token,
			IsAdmin:    isAdmin,
			CoverState: coverState,
			EditOpen:   editOpen,
			Notice:     notice,
			InfoURL:    artistInfoURL(artist),
		}))
	}
}

// artistEditNotices traduz o ?editar=<código> com que as ações de admin do
// artista redirecionam (ver redirectArtistEditor em admin.go) na mensagem
// mostrada no painel "Editar artista". Código desconhecido (ex.: "1") só
// abre o painel.
var artistEditNotices = map[string]pages.ArtistEditNotice{
	"capa-salva":      {Text: "Capa atualizada. Ela já vale no player, nos blocos e em todas as páginas."},
	"capa-automatica": {Text: "Capa customizada removida. A busca automática foi iniciada e a capa aparece em instantes (recarregue a página)."},
	"capa-padrao":     {Text: "Capa trocada pelo logotipo padrão. A busca automática fica travada para este artista."},
	"erro-arquivo":    {Text: "Arquivo inválido ou maior que 10 MB.", IsError: true},
	"erro-imagem":     {Text: "Não foi possível converter a imagem enviada. Tente outro arquivo (JPG, PNG ou WebP).", IsError: true},
	"erro-escolha":    {Text: "Não foi possível baixar a capa escolhida. Tente outra opção ou faça uma nova busca.", IsError: true},
	"erro-interno":    {Text: "Erro interno ao salvar a capa. Tente de novo.", IsError: true},
}

// artistCoverState descreve, para o painel de admin, de onde vem a capa
// atual do artista e se a busca automática ainda pode trocá-la.
func artistCoverState(r *http.Request, app *App, artist string) pages.ArtistCoverState {
	row, err := app.ArtistCovers.Get(r.Context(), artist)
	if err != nil || row == nil {
		return pages.ArtistCoverState{Kind: "none"}
	}
	source := ""
	if row.Source != nil {
		source = *row.Source
	}
	hasCover := row.CoverPath != nil && *row.CoverPath != ""
	switch {
	case row.IsManual && source == "default":
		return pages.ArtistCoverState{Kind: "default"}
	case row.IsManual:
		return pages.ArtistCoverState{Kind: "manual", Source: source}
	case hasCover:
		return pages.ArtistCoverState{Kind: "auto", Source: source}
	default:
		return pages.ArtistCoverState{Kind: "none"}
	}
}
