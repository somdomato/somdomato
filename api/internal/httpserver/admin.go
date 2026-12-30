// Painel administrativo: login/logout, dashboard, músicas, pedidos,
// vinhetas e usuários — porta de src/app/admin/* e src/actions/admin.ts.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/artistcover"
	"github.com/somdomato/somdomato/api/internal/audiofile"
	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/internal/autodownload"
	"github.com/somdomato/somdomato/api/internal/cover"
	"github.com/somdomato/somdomato/api/internal/icecastclient"
	"github.com/somdomato/somdomato/api/internal/requests"
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/internal/songs"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
	"github.com/somdomato/somdomato/api/slug"
	"github.com/somdomato/somdomato/web/templates/pages"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

func registerAdminRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /admin/login", handleAdminLoginForm(app))
	mux.HandleFunc("POST /admin/login", requireCSRF(handleAdminLoginSubmit(app)))
	mux.HandleFunc("POST /admin/logout", requireAuth(app, handleAdminLogout(app)))

	mux.HandleFunc("GET /admin", requireAuth(app, handleAdminDashboard(app)))
	mux.HandleFunc("POST /admin/streams/{genre}/pular", requireAuth(app, requireCSRF(handleAdminSkipStream(app))))

	mux.HandleFunc("GET /admin/musicas", requirePermission(app, rbac.PermSongsEditTags, handleAdminSongsList(app)))
	mux.HandleFunc("POST /admin/musicas/radios-tematicas", requirePermission(app, rbac.PermSongsEditTags, requireCSRF(handleAdminGenreExclusiveUpdate(app))))
	mux.HandleFunc("GET /admin/musicas/eventos", requirePermission(app, rbac.PermSongsEditTags, handleAdminSongsEvents(app)))
	mux.HandleFunc("GET /admin/musicas/{id}", requirePermission(app, rbac.PermSongsEditTags, handleAdminSongEditForm(app)))
	mux.HandleFunc("POST /admin/musicas/{id}", requirePermission(app, rbac.PermSongsEditTags, requireCSRF(handleAdminSongUpdate(app))))
	mux.HandleFunc("GET /admin/musicas/{id}/audio", requirePermission(app, rbac.PermSongsEditTags, handleAdminSongAudio(app)))
	mux.HandleFunc("POST /admin/musicas/{id}/campo", requirePermission(app, rbac.PermSongsEditTags, requireCSRFHeader(handleAdminSongField(app))))
	mux.HandleFunc("POST /admin/musicas/{id}/tocar", requirePermission(app, rbac.PermRequestsManage, requireCSRF(handleAdminPlaySong(app))))
	mux.HandleFunc("POST /admin/musicas/{id}/remover", requirePermission(app, rbac.PermSongsDelete, requireCSRF(handleAdminSongDelete(app))))
	mux.HandleFunc("POST /admin/musicas/{id}/capa", requirePermission(app, rbac.PermSongsEditTags, limitBody(maxSongCoverUpload+64<<10, requireCSRF(handleAdminSongCoverUpload(app)))))
	mux.HandleFunc("POST /admin/musicas/{id}/capa/remover", requirePermission(app, rbac.PermSongsEditTags, requireCSRF(handleAdminSongCoverRemove(app))))
	mux.HandleFunc("POST /admin/artistas/{artist}/renomear", requirePermission(app, rbac.PermSongsEditTags, requireCSRF(handleAdminArtistRename(app))))
	mux.HandleFunc("POST /admin/artistas/{artist}/capa", requirePermission(app, rbac.PermSongsEditTags, limitBody(maxArtistCoverUpload+64<<10, requireCSRF(handleAdminArtistCoverUpload(app)))))
	mux.HandleFunc("POST /admin/artistas/{artist}/capa/remover", requirePermission(app, rbac.PermSongsEditTags, requireCSRF(handleAdminArtistCoverRemove(app))))
	mux.HandleFunc("POST /admin/artistas/{artist}/capa/apagar", requirePermission(app, rbac.PermSongsEditTags, requireCSRF(handleAdminArtistCoverDelete(app))))
	mux.HandleFunc("GET /admin/artistas/{artist}/capa/candidatas", requirePermission(app, rbac.PermSongsEditTags, handleAdminArtistCoverCandidates(app)))
	mux.HandleFunc("POST /admin/artistas/{artist}/capa/escolher", requirePermission(app, rbac.PermSongsEditTags, requireCSRF(handleAdminArtistCoverChoose(app))))

	mux.HandleFunc("GET /admin/pedidos", requirePermission(app, rbac.PermRequestsManage, handleAdminRequestsList(app)))
	mux.HandleFunc("POST /admin/pedidos/{id}/remover", requirePermission(app, rbac.PermRequestsManage, requireCSRF(handleAdminRequestRemove(app))))

	mux.HandleFunc("GET /admin/envios", requirePermission(app, rbac.PermUploadsManage, handleAdminUploadsList(app)))
	mux.HandleFunc("POST /admin/envios/automatico", requirePermission(app, rbac.PermUploadsManage, requireCSRF(handleAdminAutoDownloadUpdate(app))))
	mux.HandleFunc("POST /admin/envios/arquivo", requirePermission(app, rbac.PermUploadsManage, limitBody(maxSongUpload, parseSongUpload(requireCSRF(handleAdminUploadFile(app))))))
	mux.HandleFunc("GET /admin/envios/{id}", requirePermission(app, rbac.PermUploadsManage, handleAdminUploadEditForm(app)))
	mux.HandleFunc("POST /admin/envios/{id}", requirePermission(app, rbac.PermUploadsManage, requireCSRF(handleAdminUploadUpdate(app))))
	mux.HandleFunc("POST /admin/envios/{id}/aprovar", requirePermission(app, rbac.PermUploadsManage, requireCSRF(handleAdminUploadApprove(app))))
	mux.HandleFunc("POST /admin/envios/{id}/negar", requirePermission(app, rbac.PermUploadsManage, requireCSRF(handleAdminUploadReject(app))))

	registerAdminJingleRoutes(mux, app)
	registerAdminHomeRoutes(mux, app)
	registerAdminToastRoutes(mux, app)
	registerAdminLoginsRoutes(mux, app)
	registerAdminAvatarsRoutes(mux, app)

	mux.HandleFunc("GET /admin/usuarios", requirePermission(app, rbac.PermUsersManage, handleAdminUsersList(app)))
	mux.HandleFunc("POST /admin/usuarios", requirePermission(app, rbac.PermUsersManage, requireCSRF(handleAdminUserCreate(app))))
	mux.HandleFunc("POST /admin/usuarios/chat", requirePermission(app, rbac.PermUsersManage, requireCSRF(handleAdminChatUserAdd(app))))
	mux.HandleFunc("POST /admin/usuarios/chat/papel", requirePermission(app, rbac.PermUsersManage, requireCSRF(handleAdminChatUserRole(app))))
	mux.HandleFunc("POST /admin/usuarios/{id}/papel", requirePermission(app, rbac.PermUsersManage, requireCSRF(handleAdminUserRoleUpdate(app))))
	mux.HandleFunc("POST /admin/usuarios/{id}/remover", requirePermission(app, rbac.PermUsersManage, requireCSRF(handleAdminUserDelete(app))))

	mux.HandleFunc("GET /admin/permissoes", requirePermission(app, rbac.PermUsersManage, handleAdminPermissionsList(app)))
	mux.HandleFunc("POST /admin/permissoes/{role}/{permissao}/alternar", requirePermission(app, rbac.PermUsersManage, requireCSRF(handleAdminPermissionToggle(app))))

	mux.HandleFunc("GET /admin/perfil", requireAuth(app, handleAdminProfileForm(app)))
	mux.HandleFunc("POST /admin/perfil/senha", requireAuth(app, requireCSRF(handleAdminProfilePasswordUpdate(app))))

	mux.HandleFunc("GET /admin/estatisticas", requirePermission(app, rbac.PermStatsView, handleAdminStats(app)))
	mux.HandleFunc("GET /admin/estatisticas/eventos", requirePermission(app, rbac.PermStatsView, handleAdminStatsEvents(app)))
	mux.HandleFunc("GET /admin/estatisticas.csv", requirePermission(app, rbac.PermStatsView, handleAdminStatsCSV(app)))
}

// --- Autenticação -----------------------------------------------------------

func handleAdminLoginForm(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := currentSession(app, r)
		if s.isAdmin() {
			http.Redirect(w, r, "/admin", http.StatusSeeOther)
			return
		}
		msg := ""
		if s != nil {
			msg = "Você está logado como " + s.account() + ", que não tem acesso ao painel."
		}
		render(w, admintpl.Login(ensureCSRFCookie(w, r), msg))
	}
}

func handleAdminLoginSubmit(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// O mesmo login do site (ver authenticate), só que exige um papel.
		email := strings.TrimSpace(r.FormValue("email"))
		password := r.FormValue("password")

		if !loginLimiter.Allow(limitKey(r)) {
			token := ensureCSRFCookie(w, r)
			w.WriteHeader(http.StatusTooManyRequests)
			render(w, admintpl.Login(token, "Muitas tentativas. Tente de novo em alguns minutos."))
			return
		}

		user, err := authenticate(app, r, email, password)
		if err != nil {
			status, msg := http.StatusUnauthorized, "Usuário ou senha inválidos."
			if errors.Is(err, auth.ErrInvalidCredentials) {
				recordLogin(app, r, email, models.LoginFailed)
			} else {
				app.Log.Error("autenticando", "error", err)
				status, msg = http.StatusBadGateway, "Não foi possível conferir a senha agora. Tente de novo em instantes."
			}
			token := ensureCSRFCookie(w, r)
			w.WriteHeader(status)
			render(w, admintpl.Login(token, msg))
			return
		}
		if !rbac.IsAdminRole(user.Role) {
			recordLogin(app, r, email, models.LoginDenied)
			token := ensureCSRFCookie(w, r)
			w.WriteHeader(http.StatusForbidden)
			render(w, admintpl.Login(token, "Este usuário não tem acesso ao painel."))
			return
		}

		if err := openSession(w, r, app, user, email, r.FormValue("remember") != ""); err != nil {
			app.Log.Error("criando sessão", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		recordLogin(app, r, email, models.LoginOK)
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	}
}

func handleAdminLogout(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		endSession(w, app)
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
	}
}

// --- Dashboard ---------------------------------------------------------------

func handleAdminDashboard(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		snapshot := icecastclient.Fetch(ctx, http.DefaultClient, app.Cfg.IcecastStatusURL)
		mounts := map[string]icecastclient.MountpointListeners{}
		for _, m := range snapshot.Mountpoints {
			mounts[m.Mountpoint] = m
		}

		var rows []admintpl.DashboardRow
		for _, g := range config.AllGenres {
			var title, artist string
			err := app.Pool.QueryRow(ctx, `
				SELECT s.title, s.artist FROM queue_entries qe JOIN songs s ON s.id = qe.song_id
				WHERE qe.genre = $1 AND qe.status = 'current' LIMIT 1`, string(g)).Scan(&title, &artist)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				app.Log.Error("dashboard: buscando faixa atual", "error", err, "genre", g)
			}
			// Sem linha "current" (ex.: on_track não confirmado, ou a música
			// foi apagada e levou a linha junto via CASCADE), mostra o que o
			// Icecast diz estar no ar em vez de um card vazio.
			if title == "" {
				m := mounts[string(g)]
				title, artist = m.Title, m.Artist
			}
			if title == "" {
				title = "—"
			}
			rows = append(rows, admintpl.DashboardRow{
				Genre: g, NowTitle: title, NowArtist: artist, Listeners: mounts[string(g)].Listeners,
			})
		}

		token := ensureCSRFCookie(w, r)
		player := buildPlayerData(ctx, app, config.DefaultGenre)
		render(w, admintpl.Dashboard(rows, token, &player))
	}
}

// handleAdminSkipStream pula a faixa atual do AutoDJ da stream pedindo ao
// Liquidsoap; a próxima faixa é a do pedido (se houver) ou a do AutoDJ, pois
// /internal/music já prioriza a fila de pedidos.
func handleAdminSkipStream(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		genre := r.PathValue("genre")
		if !config.IsValidGenre(genre) {
			http.NotFound(w, r)
			return
		}

		if err := requestLiquidsoapSkip(r.Context(), app, genre, false); err != nil {
			app.Log.Error("pulando faixa no liquidsoap", "error", err, "genre", genre)
			http.Error(w, "não foi possível pular a faixa no Liquidsoap", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// requestLiquidsoapSkip pede ao Liquidsoap (harbor /skip) que pule a faixa
// atual da stream. Com flush, descarta antes as faixas já pré-carregadas
// pelo request.dynamic e busca uma nova em /internal/music — necessário
// quando a cabeça da fila acabou de mudar (ex.: "Tocar" do admin), senão o
// Liquidsoap tocaria a faixa que já tinha pré-carregado.
func requestLiquidsoapSkip(ctx context.Context, app *App, genre string, flush bool) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	q := url.Values{"genre": {genre}}
	if flush {
		q.Set("flush", "1")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, app.Cfg.LiquidsoapSkipURL+"?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("montando requisição de skip: %w", err)
	}
	req.Header.Set("X-Internal-Token", app.Cfg.InternalRadioToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("liquidsoap recusou o skip: status %d", resp.StatusCode)
	}
	return nil
}

// --- Músicas -------------------------------------------------------------

func songsPerPage(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return admintpl.SongsDefaultPerPage
	}
	if slices.Contains(admintpl.SongsPerPageOptions, n) {
		return n
	}
	return admintpl.SongsDefaultPerPage
}

// songsPageFromValues lê o estado de busca/paginação/ordenação da lista de
// músicas (query string ou formulário), normalizando valores inválidos.
func songsPageFromValues(v url.Values) admintpl.SongsPageInfo {
	page, _ := strconv.Atoi(v.Get("page"))
	if page < 1 {
		page = 1
	}
	sort, dir := v.Get("sort"), v.Get("dir")
	// "order" (seletor compacto do celular) traz chave e direção juntas,
	// ex. "created.desc".
	if order := v.Get("order"); order != "" {
		sort, dir, _ = strings.Cut(order, ".")
	}
	if _, ok := songs.AdminSortColumns[sort]; !ok {
		sort = admintpl.SongsDefaultSort
	}
	if dir != "asc" && dir != "desc" {
		dir = admintpl.SongsDefaultDir(sort)
	}
	return admintpl.SongsPageInfo{
		Query:   v.Get("q"),
		PerPage: songsPerPage(v.Get("per_page")),
		Page:    page,
		Sort:    sort,
		Dir:     dir,
	}
}

// loadAdminSongs busca a página pedida da lista de músicas do admin e
// preenche o total; páginas além da última caem na última.
func loadAdminSongs(ctx context.Context, app *App, info admintpl.SongsPageInfo) ([]models.Song, admintpl.SongsPageInfo) {
	total, err := app.Songs.CountFiltered(ctx, info.Query)
	if err != nil {
		app.Log.Error("contando músicas (admin)", "error", err)
	}
	info.Total = total
	if last := info.TotalPages(); info.Page > last {
		info.Page = last
	}
	offset := 0
	if info.PerPage > 0 {
		offset = (info.Page - 1) * info.PerPage
	}
	list, err := app.Songs.ListPaged(ctx, info.Query, info.Sort, info.Dir == "desc", info.PerPage, offset)
	if err != nil {
		app.Log.Error("listando músicas (admin)", "error", err)
	}
	fillPlayCounts(ctx, app, list)
	fillLastPlayed(ctx, app, list)
	return list, info
}

func handleAdminSongsList(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, pageInfo := loadAdminSongs(r.Context(), app, songsPageFromValues(r.URL.Query()))
		query := pageInfo.Query

		if isHXRequest(r) {
			token := ensureCSRFCookie(w, r)
			render(w, admintpl.SongsTable(list, token, pageInfo))
			return
		}
		token := ensureCSRFCookie(w, r)
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.SongsList(list, query, token, pageInfo, buildGenreExclusiveInfo(r.Context(), app), &player))
	}
}

// buildGenreExclusiveInfo monta o painel "Rádios temáticas" de
// /admin/musicas; erros de leitura só são logados.
func buildGenreExclusiveInfo(ctx context.Context, app *App) admintpl.GenreExclusiveInfo {
	info := admintpl.GenreExclusiveInfo{ThresholdPct: settings.DefaultGenreExclusivePct}
	list, err := app.Queue.GenreExclusivities(ctx)
	if err != nil {
		app.Log.Error("calculando exclusividade das rádios temáticas", "error", err)
		return info
	}
	for _, g := range list {
		info.ThresholdPct = g.Threshold
		info.Genres = append(info.Genres, admintpl.GenreExclusiveRow{
			Genre: g.Genre, Count: g.Count, Pct: g.Pct, Exclusive: g.Exclusive,
		})
	}
	return info
}

// handleAdminGenreExclusiveUpdate salva o percentual do catálogo a partir do
// qual as rádios temáticas tocam só o próprio gênero; responde com o painel
// atualizado (htmx). A regra vale na próxima reposição da fila de cada rádio.
func handleAdminGenreExclusiveUpdate(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := strings.ReplaceAll(strings.TrimSpace(r.FormValue("threshold_pct")), ",", ".")
		pct, convErr := strconv.ParseFloat(raw, 64)
		var saveErr error
		if convErr != nil {
			saveErr = fmt.Errorf("percentual inválido")
		} else if saveErr = app.Settings.SetGenreExclusivePct(r.Context(), pct); saveErr != nil {
			app.Log.Warn("salvando percentual das rádios temáticas", "error", saveErr)
		}

		if !isHXRequest(r) {
			http.Redirect(w, r, "/admin/musicas", http.StatusSeeOther)
			return
		}
		token := ensureCSRFCookie(w, r)
		info := buildGenreExclusiveInfo(r.Context(), app)
		if saveErr != nil {
			info.Error = saveErr.Error()
		} else {
			info.Saved = true
		}
		render(w, admintpl.GenreExclusivePanel(info, token))
	}
}

// fillPlayCounts preenche PlaysCount das músicas listadas no admin (a
// listagem paginada não traz esse dado; ver songs.Store.PlayCounts). Erros só
// são logados: a tabela cai para zero reproduções.
func fillPlayCounts(ctx context.Context, app *App, list []models.Song) {
	if len(list) == 0 {
		return
	}
	ids := make([]int64, len(list))
	for i, s := range list {
		ids[i] = s.ID
	}
	counts, err := app.Songs.PlayCounts(ctx, ids)
	if err != nil {
		app.Log.Error("contando reproduções (admin)", "error", err)
		return
	}
	for i := range list {
		list[i].PlaysCount = counts[list[i].ID]
	}
}

// fillLastPlayed preenche LastPlayedAt das músicas listadas no admin.
func fillLastPlayed(ctx context.Context, app *App, list []models.Song) {
	ids := make([]int64, len(list))
	for i, s := range list {
		ids[i] = s.ID
	}
	last, err := app.Songs.LastPlayed(ctx, ids)
	if err != nil {
		app.Log.Error("buscando últimas execuções (admin)", "error", err)
		return
	}
	for i := range list {
		if at, ok := last[list[i].ID]; ok {
			list[i].LastPlayedAt = &at
		}
	}
}

func handleAdminSongEditForm(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil || song == nil {
			http.NotFound(w, r)
			return
		}
		token := ensureCSRFCookie(w, r)

		if isHXRequest(r) {
			// Aberto a partir do modal em /admin/musicas: devolve só o
			// fragmento do formulário, carregando junto o estado de
			// busca/paginação da lista (ver songEditQueryString) pra que o
			// POST de salvar devolva a tabela no mesmo lugar.
			pageInfo := songsPageFromValues(r.URL.Query())
			render(w, admintpl.SongEditFields(*song, token, pageInfo, true))
			return
		}

		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.SongEdit(*song, token, &player))
	}
}

func handleAdminSongUpdate(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil || song == nil {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "formulário inválido", http.StatusBadRequest)
			return
		}
		timeSlots := 0
		for _, v := range r.Form["time_slots"] {
			bit, _ := strconv.Atoi(v)
			timeSlots |= bit
		}
		if timeSlots == 0 {
			// Sem horário nenhum marcado (ou todos) = sem restrição de horário.
			timeSlots = int(config.SlotTodos)
		}
		title := r.FormValue("title")
		artist := r.FormValue("artist")

		newPath, err := renameSongFile(song.Path, r.FormValue("filename"))
		if err != nil {
			app.Log.Error("renomeando arquivo de música", "error", err)
			http.Error(w, "não foi possível renomear o arquivo: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := audiofile.WriteTags(newPath, audiofile.Tags{Title: title, Artist: artist}); err != nil {
			// Best-effort, como antes: o banco é a fonte de verdade do
			// catálogo; a tag no arquivo é só conveniência.
			app.Log.Error("gravando tags no arquivo de áudio", "error", err, "path", newPath)
		}

		in := songsUpdateInput(r, timeSlots)
		in.Title, in.Artist, in.Path = title, artist, newPath
		if err := app.Songs.Update(r.Context(), id, in); err != nil {
			app.Log.Error("atualizando música", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}

		if r.FormValue("modal") == "1" {
			// Salvo a partir do modal: devolve a tabela atualizada no mesmo
			// estado de busca/paginação em que o admin estava (ver
			// songEditQueryString) e dispara o fechamento do <dialog> via
			// HX-Trigger (ver static/js/admin.js).
			list, pageInfo := loadAdminSongs(r.Context(), app, songsPageFromValues(r.PostForm))
			token := ensureCSRFCookie(w, r)
			w.Header().Set("HX-Trigger", "songSaved")
			render(w, admintpl.SongsTable(list, token, pageInfo))
			return
		}
		http.Redirect(w, r, "/admin/musicas", http.StatusSeeOther)
	}
}

// handleAdminSongAudio entrega o arquivo de áudio da música para a prévia
// do admin (botão sobre a capa em /admin/musicas): toca só no navegador de
// quem clicou, sem passar pela rádio. http.ServeContent atende Range, então
// o <audio> consegue avançar/voltar sem baixar o arquivo inteiro.
func handleAdminSongAudio(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		song, err := app.Songs.GetByID(r.Context(), pathInt64(r, "id"))
		if err != nil || song == nil {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(song.Path)
		if err != nil {
			app.Log.Error("abrindo áudio para prévia", "error", err, "path", song.Path)
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		switch strings.ToLower(filepath.Ext(song.Path)) {
		case ".mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
		case ".ogg":
			w.Header().Set("Content-Type", "audio/ogg")
		}
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeContent(w, r, filepath.Base(song.Path), info.ModTime(), f)
	}
}

// songFieldMaxLen limita título/artista editados direto na tabela.
const songFieldMaxLen = 200

// handleAdminSongField altera um único campo (título, artista, gênero ou
// rotação) a partir da edição direta na tabela de /admin/musicas (ver
// static/js/admin.js) e devolve a música atualizada em JSON, para o JS
// atualizar a linha sem recarregar a tabela.
func handleAdminSongField(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		if err := r.ParseForm(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "formulário inválido"})
			return
		}
		field := r.PostFormValue("field")
		value := strings.Join(strings.Fields(r.PostFormValue("value")), " ")

		switch field {
		case "title", "artist":
			if value == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "o campo não pode ficar vazio"})
				return
			}
			if len([]rune(value)) > songFieldMaxLen {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "texto longo demais"})
				return
			}
		case "genre":
			if !config.IsValidGenre(value) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "gênero inválido"})
				return
			}
		case "rotation":
			if _, ok := config.RotationWeights[config.RotationType(value)]; !ok {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rotação inválida"})
				return
			}
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "campo inválido"})
			return
		}

		if err := app.Songs.UpdateField(r.Context(), id, field, value); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "música não encontrada"})
				return
			}
			app.Log.Error("atualizando campo da música", "error", err, "field", field)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro interno"})
			return
		}
		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil || song == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "música não encontrada"})
			return
		}
		if field == "title" || field == "artist" {
			// Best-effort, como no formulário completo: o banco é a fonte de
			// verdade; a tag no arquivo é só conveniência.
			if err := audiofile.WriteTags(song.Path, audiofile.Tags{Title: song.Title, Artist: song.Artist}); err != nil {
				app.Log.Error("gravando tags no arquivo de áudio", "error", err, "path", song.Path)
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{
			"title":       song.Title,
			"artist":      song.Artist,
			"genre":       song.Genre,
			"genre_label": config.Genre(song.Genre).Label(),
			"rotation":    song.Rotation,
		})
	}
}

func songsUpdateInput(r *http.Request, timeSlots int) songs.UpdateInput {
	return songs.UpdateInput{
		Title:            r.FormValue("title"),
		Artist:           r.FormValue("artist"),
		Genre:            r.FormValue("genre"),
		Rotation:         r.FormValue("rotation"),
		TimeSlots:        timeSlots,
		AllowedInGeneral: r.FormValue("allowed_in_general") == "on",
	}
}

// renameSongFile renomeia o arquivo em disco para o nome informado,
// mantendo-o no mesmo diretório. filename vazio ou igual ao nome atual é
// um no-op. Rejeita qualquer componente de caminho (barras, "..") para não
// permitir escrever fora do diretório da música, e rejeita troca de
// extensão: renomear não converte o áudio, e um .ogg chamado .mp3 (ou
// vice-versa) quebraria a gravação de tags e o Content-Type servido.
func renameSongFile(currentPath, filename string) (string, error) {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return currentPath, nil
	}
	if filename != filepath.Base(filename) || filename == "." || filename == ".." {
		return "", fmt.Errorf("nome de arquivo inválido")
	}
	if !strings.EqualFold(filepath.Ext(filename), filepath.Ext(currentPath)) {
		return "", fmt.Errorf("a extensão do arquivo não pode ser alterada (mantenha %q)", filepath.Ext(currentPath))
	}
	newPath := filepath.Join(filepath.Dir(currentPath), filename)
	if newPath == currentPath {
		return currentPath, nil
	}
	if _, err := os.Stat(newPath); err == nil {
		return "", fmt.Errorf("já existe um arquivo com esse nome")
	}
	if err := os.Rename(currentPath, newPath); err != nil {
		return "", fmt.Errorf("renomeando arquivo: %w", err)
	}
	return newPath, nil
}

// handleAdminSongDelete apaga a música do banco (requests/queue_entries
// caem em cascata) e remove o arquivo de áudio do disco.
func handleAdminSongDelete(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil || song == nil {
			http.NotFound(w, r)
			return
		}
		if err := app.Songs.Delete(r.Context(), id); err != nil {
			app.Log.Error("apagando música", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		if err := os.Remove(song.Path); err != nil && !os.IsNotExist(err) {
			app.Log.Error("removendo arquivo de música do disco", "error", err, "path", song.Path)
		}
		w.WriteHeader(http.StatusOK)
	}
}

// maxSongCoverUpload limita o upload manual de capa de música — mesmo teto
// usado para capa de artista, só uma trava de sanidade.
const maxSongCoverUpload = 10 << 20 // 10MB

// handleAdminSongCoverUpload recebe uma imagem enviada pelo admin em
// /admin/musicas/{id}, converte para webp e grava como capa da música.
// Como resolveCoverAsync só sobrescreve capas vazias/padrão (ver
// internal_radio.go), a capa enviada aqui nunca é sobrescrita automaticamente.
func handleAdminSongCoverUpload(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil || song == nil {
			http.NotFound(w, r)
			return
		}

		if err := r.ParseMultipartForm(maxSongCoverUpload); err != nil {
			http.Error(w, "arquivo inválido ou grande demais", http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("cover")
		if err != nil {
			http.Error(w, "capa não enviada", http.StatusBadRequest)
			return
		}
		defer file.Close()

		data, err := io.ReadAll(io.LimitReader(file, maxSongCoverUpload+1))
		if err != nil || len(data) == 0 || len(data) > maxSongCoverUpload {
			http.Error(w, "arquivo inválido ou grande demais", http.StatusBadRequest)
			return
		}

		path, err := cover.SaveUploaded(app.ArtistCoverResolver.CwebpPath(), id, data, app.Cfg.CoversDir)
		if err != nil {
			app.Log.Error("salvando capa manual de música", "error", err)
			http.Error(w, "não foi possível processar a imagem enviada", http.StatusInternalServerError)
			return
		}
		if err := app.Songs.UpdateCover(r.Context(), id, path); err != nil {
			app.Log.Error("gravando capa manual de música", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}

		http.Redirect(w, r, "/admin/musicas/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
	}
}

// handleAdminSongCoverRemove limpa a capa manual da música, devolvendo-a à
// resolução automática (extração de ID3 na próxima vez que ela tocar).
func handleAdminSongCoverRemove(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil || song == nil {
			http.NotFound(w, r)
			return
		}
		if err := app.Songs.UpdateCover(r.Context(), id, ""); err != nil {
			app.Log.Error("removendo capa de música", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/admin/musicas/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
	}
}

// handleAdminPlaySong injeta uma música fora da fila normal — equivalente a
// /api/admin/play: ignora as proteções anti-repetição (só admin pode).
func handleAdminPlaySong(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil || song == nil {
			http.NotFound(w, r)
			return
		}
		// Só agenda a música na cabeça da fila e pede ao Liquidsoap para
		// trocar de faixa: o "tocando agora" é atualizado pelo on_track
		// (/internal/music/started) quando ela de fato entrar no ar.
		if err := app.Queue.PlayNext(r.Context(), song.Genre, song.ID); err != nil {
			app.Log.Error("agendando música manualmente", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		broadcastQueueUpdated(app, r.Context(), song.Genre)
		if err := requestLiquidsoapSkip(r.Context(), app, song.Genre, true); err != nil {
			app.Log.Error("trocando faixa no liquidsoap", "error", err, "genre", song.Genre)
			http.Error(w, "não foi possível falar com o Liquidsoap", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleAdminArtistRename renomeia um artista em todas as músicas dele —
// disparado a partir do formulário "Editar artista" em /artistas/{artist}.
func handleAdminArtistRename(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		oldName := r.PathValue("artist")
		newName := strings.TrimSpace(r.FormValue("artist"))
		if newName == "" {
			http.Error(w, "nome do artista inválido", http.StatusBadRequest)
			return
		}
		if err := app.Songs.RenameArtist(r.Context(), oldName, newName); err != nil {
			app.Log.Error("renomeando artista", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, slug.ArtistPath(newName), http.StatusSeeOther)
	}
}

// maxArtistCoverUpload limita o upload manual de capa de artista — bem
// acima de qualquer foto razoável, só uma trava de sanidade.
const maxArtistCoverUpload = 10 << 20 // 10MB

// Todas as ações de capa do artista voltam para a página do artista com o
// painel "Editar artista" aberto e uma mensagem de resultado (ver
// artistEditNotices em public.go). Erros também redirecionam: os
// formulários são enviados pelo hx-boost, e o htmx descarta respostas 4xx/5xx
// sem mostrar nada — era isso que fazia a troca de capa "às vezes não
// funcionar" sem nenhum aviso.
func redirectArtistEditor(w http.ResponseWriter, r *http.Request, artist, notice string) {
	http.Redirect(w, r, slug.ArtistPath(artist)+"?editar="+url.QueryEscape(notice), http.StatusSeeOther)
}

// replaceArtistCover troca a capa do artista em artist_covers (via set) e
// apaga do disco o arquivo anterior, se ninguém mais o usa. Como cada capa
// tem um nome de arquivo próprio (ver artistcover.SaveCover), o arquivo
// antigo nunca é o novo.
func replaceArtistCover(r *http.Request, app *App, artist string, set func() error) error {
	existing, err := app.ArtistCovers.Get(r.Context(), artist)
	if err != nil {
		return err
	}
	if err := set(); err != nil {
		return err
	}
	if existing != nil && existing.CoverPath != nil {
		app.ArtistCoverResolver.RemoveUnusedFile(r.Context(), *existing.CoverPath)
	}
	return nil
}

// handleAdminArtistCoverUpload recebe uma imagem enviada pelo admin,
// converte pra webp (mesmo helper usado pela busca automática) e marca a
// capa como manual — a partir daí artistcover.Resolve nunca mais sobrescreve
// este artista.
func handleAdminArtistCoverUpload(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		artist := r.PathValue("artist")

		if err := r.ParseMultipartForm(maxArtistCoverUpload); err != nil {
			redirectArtistEditor(w, r, artist, "erro-arquivo")
			return
		}
		file, _, err := r.FormFile("cover")
		if err != nil {
			redirectArtistEditor(w, r, artist, "erro-arquivo")
			return
		}
		defer file.Close()

		data, err := io.ReadAll(io.LimitReader(file, maxArtistCoverUpload+1))
		if err != nil || len(data) == 0 || len(data) > maxArtistCoverUpload {
			redirectArtistEditor(w, r, artist, "erro-arquivo")
			return
		}

		path, err := artistcover.SaveCover(app.ArtistCoverResolver.CwebpPath(), artist, data, app.Cfg.CoversDir)
		if err != nil {
			app.Log.Error("salvando capa manual de artista", "error", err)
			redirectArtistEditor(w, r, artist, "erro-imagem")
			return
		}
		if err := replaceArtistCover(r, app, artist, func() error {
			return app.ArtistCovers.SetManual(r.Context(), artist, path, "manual")
		}); err != nil {
			app.Log.Error("gravando capa manual de artista", "error", err)
			app.ArtistCoverResolver.RemoveUnusedFile(r.Context(), path)
			redirectArtistEditor(w, r, artist, "erro-interno")
			return
		}

		redirectArtistEditor(w, r, artist, "capa-salva")
	}
}

// handleAdminArtistCoverRemove apaga a customização manual e devolve o
// artista à busca automática — que já é disparada aqui, em segundo plano,
// em vez de esperar a próxima música dele tocar.
func handleAdminArtistCoverRemove(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		artist := r.PathValue("artist")

		oldPath, err := app.ArtistCovers.ClearManual(r.Context(), artist)
		if err != nil {
			app.Log.Error("removendo capa manual de artista", "error", err)
			redirectArtistEditor(w, r, artist, "erro-interno")
			return
		}
		if oldPath != nil {
			app.ArtistCoverResolver.RemoveUnusedFile(r.Context(), *oldPath)
		}
		go app.ArtistCoverResolver.Resolve(app.backgroundContext(), artist)

		redirectArtistEditor(w, r, artist, "capa-automatica")
	}
}

// handleAdminArtistCoverDelete descarta a capa atual do artista (automática
// ou manual) e volta pro logotipo padrão do site, travando a busca
// automática — ver Store.SetDefault. É o oposto de
// handleAdminArtistCoverRemove: serve pra descartar de vez uma capa ruim sem
// que a próxima música do artista dispare uma nova tentativa.
func handleAdminArtistCoverDelete(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		artist := r.PathValue("artist")
		if err := replaceArtistCover(r, app, artist, func() error {
			return app.ArtistCovers.SetDefault(r.Context(), artist, cover.DefaultCover)
		}); err != nil {
			app.Log.Error("apagando capa de artista", "error", err)
			redirectArtistEditor(w, r, artist, "erro-interno")
			return
		}
		redirectArtistEditor(w, r, artist, "capa-padrao")
	}
}

// handleAdminArtistCoverCandidates faz a busca forçada de capas (Deezer,
// iTunes e Wikidata, ver Resolver.FindCandidates) e devolve só o fragmento
// com as miniaturas — carregado via htmx dentro do painel "Editar artista",
// sem navegar, pra que o painel continue aberto e o admin veja o indicador
// de carregamento enquanto a busca roda.
func handleAdminArtistCoverCandidates(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		artist := r.PathValue("artist")
		var candidates []pages.CoverCandidate
		for _, c := range app.ArtistCoverResolver.FindCandidates(r.Context(), artist) {
			candidates = append(candidates, pages.CoverCandidate{Source: c.Source, ThumbURL: c.ThumbURL, FullURL: c.FullURL})
		}
		render(w, pages.ArtistCoverCandidates(artist, candidates, ensureCSRFCookie(w, r)))
	}
}

// handleAdminArtistCoverChoose baixa, converte e grava como capa manual a
// candidata que o admin escolheu na busca forçada.
func handleAdminArtistCoverChoose(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		artist := r.PathValue("artist")
		chosenURL := r.FormValue("url")
		source := r.FormValue("source")
		if chosenURL == "" {
			redirectArtistEditor(w, r, artist, "erro-escolha")
			return
		}

		var newPath string
		if err := replaceArtistCover(r, app, artist, func() error {
			p, err := app.ArtistCoverResolver.ApplyCandidate(r.Context(), artist, source, chosenURL)
			newPath = p
			return err
		}); err != nil {
			app.Log.Error("aplicando capa candidata", "artist", artist, "error", err)
			if newPath != "" {
				app.ArtistCoverResolver.RemoveUnusedFile(r.Context(), newPath)
			}
			redirectArtistEditor(w, r, artist, "erro-escolha")
			return
		}

		redirectArtistEditor(w, r, artist, "capa-salva")
	}
}

// --- Pedidos -------------------------------------------------------------

const servedRequestsLimit = 50

func handleAdminRequestsList(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		pending, err := app.Requests.SearchPending(r.Context(), query)
		if err != nil {
			app.Log.Error("listando pedidos (admin)", "error", err)
		}
		// Pedidos saem da fila assim que o Liquidsoap os pré-carrega; sem os
		// já atendidos a tela fica vazia quase o tempo todo.
		served, err := app.Requests.SearchServed(r.Context(), query, servedRequestsLimit)
		if err != nil {
			app.Log.Error("listando pedidos atendidos (admin)", "error", err)
		}
		token := ensureCSRFCookie(w, r)
		if isHXRequest(r) {
			render(w, admintpl.RequestsTable(toPendingRows(pending), toServedRows(served), token, query))
			return
		}
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.RequestsList(toPendingRows(pending), toServedRows(served), token, query, &player))
	}
}

func toPendingRows(pending []requests.PendingRequest) []admintpl.PendingRequestRow {
	var out []admintpl.PendingRequestRow
	for _, p := range pending {
		out = append(out, admintpl.PendingRequestRow{RequestID: p.RequestID, Position: p.Position, SongTitle: p.Song.Title, SongArtist: p.Song.Artist, SongCover: p.Song.Cover})
	}
	return out
}

func toServedRows(served []requests.ServedRequest) []admintpl.ServedRequestRow {
	var out []admintpl.ServedRequestRow
	for _, s := range served {
		out = append(out, admintpl.ServedRequestRow{SongTitle: s.Title, SongArtist: s.Artist, SongCover: s.Cover, RequestedBy: s.RequestedBy, RequestedAt: s.RequestedAt, Status: s.Status})
	}
	return out
}

func handleAdminRequestRemove(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		if err := app.Requests.Remove(r.Context(), id); err != nil {
			app.Log.Error("removendo pedido", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		broadcastQueueUpdated(app, r.Context(), string(config.GenreGeral))
		w.WriteHeader(http.StatusOK)
	}
}

// --- Envios ----------------------------------------------------------------

const uploadsPerPage = 20

func handleAdminUploadsList(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := r.URL.Query().Get("status")
		if _, ok := uploadStatusValues[status]; status != "" && !ok {
			status = ""
		}
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}

		list, err := app.Uploads.ListByStatus(r.Context(), status, query, uploadsPerPage, (page-1)*uploadsPerPage)
		if err != nil {
			app.Log.Error("listando envios (admin)", "error", err)
		}
		total, err := app.Uploads.CountByStatus(r.Context(), status, query)
		if err != nil {
			app.Log.Error("contando envios (admin)", "error", err)
		}

		pageInfo := admintpl.UploadsPageInfo{Status: status, Query: query, PerPage: uploadsPerPage, Page: page, Total: total}

		token := ensureCSRFCookie(w, r)
		if isHXRequest(r) {
			render(w, admintpl.UploadsTable(list, token, pageInfo))
			return
		}
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.UploadsList(list, token, pageInfo, buildAutoDownloadInfo(r.Context(), app),
			uploadFileNotice(r), uploadFileErrors[r.URL.Query().Get("erro")], &player))
	}
}

// buildAutoDownloadInfo monta o painel de download automático de
// /admin/envios; erros de leitura só são logados (o painel cai nos padrões).
func buildAutoDownloadInfo(ctx context.Context, app *App) admintpl.AutoDownloadInfo {
	cfg, err := app.Settings.GetAutoDownload(ctx)
	if err != nil {
		app.Log.Error("lendo configuração de download automático", "error", err)
	}
	info := admintpl.AutoDownloadInfo{
		Enabled: cfg.Enabled, CooldownHours: cfg.CooldownHours, IntervalHours: cfg.IntervalHours,
		MinHours: settings.MinAutoDownloadCooldownHours, MaxHours: settings.MaxAutoDownloadCooldownHours,
		Available: app.Deezer != nil,
	}
	if t, ok, err := app.Uploads.LastAutoCreatedAt(ctx); err != nil {
		app.Log.Error("consultando último envio automático", "error", err)
	} else if ok {
		info.LastAuto = &t
	}
	if st := app.AutoDownload.Status(); !st.LastAttemptAt.IsZero() {
		info.LastAttempt = &st.LastAttemptAt
		info.LastError = st.LastError
		if !st.RetryAt.IsZero() {
			info.RetryAt = &st.RetryAt
		}
	}
	if next, err := autodownload.NextAt(ctx, app.Uploads, cfg); err != nil {
		app.Log.Error("consultando próximo download automático", "error", err)
	} else if !next.IsZero() {
		info.NextAt = &next
	}
	return info
}

// handleAdminAutoDownloadUpdate liga/desliga o download automático e ajusta
// o cooldown; responde com o painel atualizado (htmx).
func handleAdminAutoDownloadUpdate(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hours, convErr := strconv.Atoi(strings.TrimSpace(r.FormValue("cooldown_hours")))
		interval, intErr := strconv.Atoi(strings.TrimSpace(r.FormValue("interval_hours")))
		cfg := settings.AutoDownload{Enabled: r.FormValue("enabled") != "", CooldownHours: hours, IntervalHours: interval}

		var saveErr error
		parsed := false
		switch {
		case convErr != nil:
			saveErr = fmt.Errorf("cooldown inválido")
		case intErr != nil:
			saveErr = fmt.Errorf("intervalo inválido")
		default:
			parsed = true
			saveErr = app.Settings.SetAutoDownload(r.Context(), cfg)
		}

		token := ensureCSRFCookie(w, r)
		info := buildAutoDownloadInfo(r.Context(), app)
		if saveErr != nil {
			if parsed {
				app.Log.Warn("salvando download automático", "error", saveErr)
			}
			info.Error = saveErr.Error()
		} else {
			info.Saved = true
		}

		if !isHXRequest(r) {
			http.Redirect(w, r, "/admin/envios", http.StatusSeeOther)
			return
		}
		render(w, admintpl.AutoDownloadPanel(info, token))
	}
}

var uploadStatusValues = map[string]bool{
	"pending": true, "evaluating": true, "approved": true, "rejected": true,
}

func handleAdminUploadEditForm(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		upload, err := app.Uploads.GetByID(r.Context(), id)
		if err != nil || upload == nil {
			http.NotFound(w, r)
			return
		}
		token := ensureCSRFCookie(w, r)
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.UploadEdit(*upload, token, &player))
	}
}

func handleAdminUploadUpdate(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		title := strings.TrimSpace(r.FormValue("title"))
		artist := strings.TrimSpace(r.FormValue("artist"))
		if title == "" || artist == "" {
			http.Error(w, "título e artista são obrigatórios", http.StatusBadRequest)
			return
		}
		if err := app.Uploads.UpdateMeta(r.Context(), id, title, artist, r.FormValue("genre")); err != nil {
			app.Log.Error("atualizando envio", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/admin/envios", http.StatusSeeOther)
	}
}

// handleAdminUploadApprove insere manualmente a faixa no catálogo — mesma
// lógica usada pelo veredito automático da IA (ver groqeval.Evaluator.approve),
// só que disparada por um admin em vez do worker de avaliação.
func handleAdminUploadApprove(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		if err := app.GroqEval.ManualApprove(r.Context(), id, r.FormValue("genre")); err != nil {
			app.Log.Error("aprovando envio manualmente", "error", err)
			http.Error(w, "erro ao aprovar: "+err.Error(), http.StatusBadRequest)
			return
		}
		respondUploadAction(app, w, r, id)
	}
}

func handleAdminUploadReject(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		if err := app.GroqEval.ManualReject(r.Context(), id, ""); err != nil {
			app.Log.Error("rejeitando envio manualmente", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		respondUploadAction(app, w, r, id)
	}
}

// respondUploadAction devolve o <tr> atualizado para os botões Aprovar/Negar
// da lista (htmx, hx-swap="outerHTML") e um redirect simples para a tela de
// edição, que usa formulários POST comuns.
func respondUploadAction(app *App, w http.ResponseWriter, r *http.Request, id int64) {
	if isHXRequest(r) {
		upload, err := app.Uploads.GetByID(r.Context(), id)
		if err != nil || upload == nil {
			http.NotFound(w, r)
			return
		}
		token := ensureCSRFCookie(w, r)
		render(w, admintpl.UploadRow(*upload, token))
		return
	}
	http.Redirect(w, r, "/admin/envios", http.StatusSeeOther)
}

// --- Usuários ------------------------------------------------------------

// actorRole é o papel atual de quem fez o pedido (requireAuth o lê do banco).
func actorRole(ctx context.Context) string {
	return ctx.Value(claimsCtxKey).(*auth.Claims).Role
}

// mayChangeUser confere se quem pede pode mexer no usuário id e dar a ele
// newRole; se não, já responde o erro.
func mayChangeUser(app *App, w http.ResponseWriter, r *http.Request, id int64, newRole string) bool {
	target, err := app.Auth.GetUserByID(r.Context(), id)
	if err != nil {
		app.Log.Error("buscando usuário", "error", err)
		http.Error(w, "erro interno", http.StatusInternalServerError)
		return false
	}
	if target == nil {
		http.NotFound(w, r)
		return false
	}
	actor := actorRole(r.Context())
	if !rbac.CanAssign(actor, target.Role) || !rbac.CanAssign(actor, newRole) {
		http.Error(w, chatUserMessages["acima"].text, chatUserMessages["acima"].status)
		return false
	}
	return true
}

func handleAdminUserRoleUpdate(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		role := r.FormValue("role")
		if !rbac.IsValidRole(role) {
			http.Error(w, "papel inválido", http.StatusBadRequest)
			return
		}
		if id == r.Context().Value(claimsCtxKey).(*auth.Claims).UserID {
			http.Error(w, chatUserMessages["proprio"].text, chatUserMessages["proprio"].status)
			return
		}
		if !mayChangeUser(app, w, r, id, role) {
			return
		}
		_, err := app.Pool.Exec(r.Context(), `UPDATE users SET role = $1, updated_at = now() WHERE id = $2`, role, id)
		if err != nil {
			app.Log.Error("atualizando papel de usuário", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		// 204 em vez de redirect: o form usa hx-swap="none", e uma página
		// inteira na resposta faria o htmx processar o hx-preserve do
		// #player-bar e cortar a música.
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleAdminUserCreate cadastra um admin com e-mail. Só existe com as contas do
// chat desligadas: com elas, o cadastro é um só, o do site. A role é restrita aos
// papéis administrativos (não faz sentido criar um "user" comum por aqui).
func handleAdminUserCreate(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if app.Ergo != nil {
			http.Error(w, "o cadastro é feito no site; aqui só se dá o papel", http.StatusConflict)
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		email := strings.TrimSpace(r.FormValue("email"))
		password := r.FormValue("password")
		role := r.FormValue("role")

		if name == "" || email == "" {
			http.Error(w, "nome e e-mail são obrigatórios", http.StatusBadRequest)
			return
		}
		if len(password) < 8 {
			http.Error(w, "a senha precisa ter ao menos 8 caracteres", http.StatusBadRequest)
			return
		}
		if !rbac.IsValidRole(role) || !rbac.IsAdminRole(role) {
			http.Error(w, "papel inválido", http.StatusBadRequest)
			return
		}

		if !rbac.CanAssign(actorRole(r.Context()), role) {
			http.Error(w, chatUserMessages["acima"].text, chatUserMessages["acima"].status)
			return
		}

		hash, err := auth.HashPassword(password)
		if err != nil {
			app.Log.Error("gerando hash de senha", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}

		_, err = app.Pool.Exec(r.Context(),
			`INSERT INTO users (name, email, password_hash, role) VALUES ($1, $2, $3, $4)`,
			name, email, hash, role)
		if err != nil {
			if isUniqueViolation(err) {
				http.Error(w, "já existe um usuário com esse e-mail", http.StatusConflict)
				return
			}
			app.Log.Error("criando usuário admin", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/admin/usuarios", http.StatusSeeOther)
	}
}

// handleAdminUserDelete remove um admin. Não há FK de outras tabelas para
// users, então é um DELETE simples; a única trava é impedir que alguém
// apague a própria conta em sessão (ficaria sem sessão válida e sem
// ninguém pra desfazer).
func handleAdminUserDelete(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathInt64(r, "id")
		claims := r.Context().Value(claimsCtxKey).(*auth.Claims)
		if id == claims.UserID {
			http.Error(w, "não é possível remover a própria conta", http.StatusBadRequest)
			return
		}
		if !mayChangeUser(app, w, r, id, string(rbac.RoleUser)) {
			return
		}
		if _, err := app.Pool.Exec(r.Context(), `DELETE FROM users WHERE id = $1`, id); err != nil {
			app.Log.Error("removendo usuário", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// --- Permissões por papel ---------------------------------------------------

func handleAdminPermissionsList(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		matrix, err := loadPermissionMatrix(r.Context(), app)
		if err != nil {
			app.Log.Error("carregando matriz de permissões", "error", err)
		}
		token := ensureCSRFCookie(w, r)
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.PermissionsList(matrix, token, &player))
	}
}

func loadPermissionMatrix(ctx context.Context, app *App) (map[rbac.Role]map[rbac.Permission]bool, error) {
	matrix := make(map[rbac.Role]map[rbac.Permission]bool, len(rbac.AllRoles))
	for _, role := range rbac.AllRoles {
		matrix[role] = make(map[rbac.Permission]bool, len(rbac.AllPermissions))
	}
	rows, err := app.Pool.Query(ctx, `SELECT role, permission FROM role_permissions`)
	if err != nil {
		return matrix, err
	}
	defer rows.Close()
	for rows.Next() {
		var role, perm string
		if err := rows.Scan(&role, &perm); err != nil {
			return matrix, err
		}
		if m, ok := matrix[rbac.Role(role)]; ok {
			m[rbac.Permission(perm)] = true
		}
	}
	return matrix, rows.Err()
}

// handleAdminPermissionToggle concede ou revoga uma permissão de um papel —
// role_permissions não tem coluna booleana, então "alternar" é: se a linha
// existe, apaga; senão, insere.
func handleAdminPermissionToggle(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		role := r.PathValue("role")
		perm := r.PathValue("permissao")
		if !rbac.IsValidRole(role) || !isValidPermission(perm) {
			http.Error(w, "papel ou permissão inválidos", http.StatusBadRequest)
			return
		}
		if !rbac.CanEditPermissions(actorRole(r.Context()), role) {
			http.Error(w, "só um Super Admin muda as permissões do seu próprio papel ou de um acima", http.StatusForbidden)
			return
		}

		tag, err := app.Pool.Exec(r.Context(), `DELETE FROM role_permissions WHERE role = $1 AND permission = $2`, role, perm)
		if err != nil {
			app.Log.Error("removendo permissão", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		if tag.RowsAffected() == 0 {
			if _, err := app.Pool.Exec(r.Context(), `INSERT INTO role_permissions (role, permission) VALUES ($1, $2)`, role, perm); err != nil {
				app.Log.Error("concedendo permissão", "error", err)
				http.Error(w, "erro interno", http.StatusInternalServerError)
				return
			}
		}
		// Só a célula volta (ver admintpl.PermissionCell): redirecionar para a
		// página inteira faria o htmx mexer no #player-bar e cortar a música.
		granted := tag.RowsAffected() == 0
		render(w, admintpl.PermissionCell(rbac.Role(role), rbac.Permission(perm), granted, csrfTokenFromRequest(r)))
	}
}

func isValidPermission(p string) bool {
	for _, v := range rbac.AllPermissions {
		if string(v) == p {
			return true
		}
	}
	return false
}

// --- Perfil (própria conta) --------------------------------------------------

func handleAdminProfileForm(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims := r.Context().Value(claimsCtxKey).(*auth.Claims)
		user, err := app.Auth.GetUserByID(r.Context(), claims.UserID)
		if err != nil || user == nil {
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		token := ensureCSRFCookie(w, r)
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.Profile(*user, token, "", false, &player))
	}
}

// handleAdminProfilePasswordUpdate deixa qualquer admin logado trocar a
// própria senha — não passa por requirePermission, só requireAuth, porque
// isso não é "gerenciar usuários", é autoatendimento.
func handleAdminProfilePasswordUpdate(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims := r.Context().Value(claimsCtxKey).(*auth.Claims)
		user, err := app.Auth.GetUserByID(r.Context(), claims.UserID)
		if err != nil || user == nil {
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}

		fail := func(msg string) {
			token := ensureCSRFCookie(w, r)
			player := buildPlayerData(r.Context(), app, config.DefaultGenre)
			w.WriteHeader(http.StatusBadRequest)
			render(w, admintpl.Profile(*user, token, msg, true, &player))
		}

		current := r.FormValue("current_password")
		next := r.FormValue("new_password")
		confirm := r.FormValue("confirm_password")

		if !auth.VerifyPassword(user.PasswordHash, current) {
			fail("Senha atual incorreta.")
			return
		}
		if len(next) < 8 {
			fail("A nova senha precisa ter ao menos 8 caracteres.")
			return
		}
		if next != confirm {
			fail("A confirmação não confere com a nova senha.")
			return
		}

		hash, err := auth.HashPassword(next)
		if err != nil {
			app.Log.Error("gerando hash de senha", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		if _, err := app.Pool.Exec(r.Context(), `UPDATE users SET password_hash = $1, updated_at = now() WHERE id = $2`, hash, claims.UserID); err != nil {
			app.Log.Error("atualizando senha", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}

		user.PasswordHash = hash
		// A troca derruba as sessões abertas com o e-mail; mantém só a atual.
		if claims.Account() == "" {
			if err := startSession(w, app, user, claims.Remember); err != nil {
				app.Log.Error("renovando sessão", "error", err)
			}
		}
		token := ensureCSRFCookie(w, r)
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.Profile(*user, token, "Senha atualizada com sucesso.", false, &player))
	}
}

// --- Utilidades ------------------------------------------------------------

func pathInt64(r *http.Request, key string) int64 {
	v, _ := strconv.ParseInt(r.PathValue(key), 10, 64)
	return v
}

// isHXRequest identifica um pedido htmx por um fragmento específico (ex.: a
// busca da tabela de músicas via hx-get). Uma navegação hx-boost também manda
// HX-Request: true, mas com HX-Boosted: true junto — nesse caso queremos a
// página completa (com Shell/Layout), senão o boost troca o <body> por só o
// fragmento e o layout do painel some até um refresh.
func isHXRequest(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Boosted") != "true"
}
