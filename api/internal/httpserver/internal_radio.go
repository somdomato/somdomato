// Endpoints consumidos pelo Liquidsoap — equivalentes a /api/music e
// /api/music/started do Next.js atual, protegidos por X-Internal-Token em
// vez de heurística de IP (ver requireInternalToken em middleware.go).
package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/cover"
	"github.com/somdomato/somdomato/api/internal/queue"
	"github.com/somdomato/somdomato/api/internal/sse"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/web/templates/components"
)

func registerInternalRadioRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /internal/music", requireInternalToken(app, handleGetMusic(app)))
	mux.HandleFunc("POST /internal/music/started", requireInternalToken(app, handleMusicStarted(app)))
}

type musicResponse struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	Path         string `json:"path"`
	Cover        string `json:"cover"`
	IsJingle     bool   `json:"isJingle"`
	WasRequested bool   `json:"wasRequested,omitempty"`
}

// handleGetMusic: GET /internal/music?genre=X — seleciona a próxima faixa
// (vinheta ou música da fila) para o Liquidsoap tocar. Mesma sequência de
// passos de /api/music/route.ts: checagem de vinheta -> EnsureQueue ->
// PopNext (com retry se o arquivo não existir em disco) -> flush de pending
// órfã da chamada anterior.
func handleGetMusic(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		genre := r.URL.Query().Get("genre")
		if genre == "" || !config.IsValidGenre(genre) {
			genre = string(config.DefaultGenre)
		}

		interval, err := app.Jingles.GetJingleInterval(ctx)
		if err != nil {
			app.Log.Error("lendo intervalo de vinheta", "error", err)
			interval = 5
		}
		// "Tocar" do admin: a faixa escolhida tem que entrar logo, sem
		// vinheta na frente.
		adminHead, err := app.Queue.HeadIsAdmin(ctx, genre)
		if err != nil {
			app.Log.Error("verificando cabeça da fila", "error", err, "genre", genre)
		}
		// Comercial tem prioridade sobre a vinheta da rádio; se os dois
		// vencerem juntos, a vinheta entra logo depois do comercial. Assim
		// como as vinhetas, comerciais nunca passam por queue_entries/songs:
		// não aparecem em "Últimas"/"Próximas", não podem ser pedidos nem
		// avaliados, e o Liquidsoap não notifica on_track (isJingle).
		if !adminHead {
			ad, err := app.Jingles.NextCommercial(ctx, genre)
			if err != nil {
				app.Log.Error("buscando comercial", "error", err, "genre", genre)
			}
			if ad != nil {
				writeJSON(w, http.StatusOK, musicResponse{
					ID: ad.ID, Title: ad.Title, Artist: "Comercial", Path: ad.Path,
					Cover: cover.DefaultCover, IsJingle: true,
				})
				return
			}
		}
		if !adminHead && app.Jingles.GetSongCounter(genre) >= interval {
			jingle, err := app.Jingles.GetRandomJingle(ctx)
			if err != nil {
				app.Log.Error("buscando vinheta", "error", err)
			}
			if jingle != nil {
				app.Jingles.ResetSongCounter(genre)
				writeJSON(w, http.StatusOK, musicResponse{
					ID: jingle.ID, Title: jingle.Title, Artist: "Vinheta", Path: jingle.Path,
					Cover: cover.DefaultCover, IsJingle: true,
				})
				return
			}
		}

		if err := app.Queue.EnsureQueue(ctx, genre); err != nil {
			app.Log.Error("ensure queue", "error", err, "genre", genre)
			http.Error(w, `{"error":"falha ao preparar fila"}`, http.StatusInternalServerError)
			return
		}

		var selected *models.QueueEntry
		var wasRequested bool

		for attempt := 0; attempt < 20; attempt++ {
			entry, err := app.Queue.PopNext(ctx, genre)
			if err != nil {
				app.Log.Error("pop next", "error", err)
				http.Error(w, `{"error":"falha ao buscar música"}`, http.StatusInternalServerError)
				return
			}
			if entry == nil {
				break
			}

			if entry.Source == models.SourceRequest && entry.RequestID != nil {
				if _, err := app.Pool.Exec(ctx, `DELETE FROM requests WHERE id = $1`, *entry.RequestID); err != nil {
					app.Log.Error("removendo pedido consumido", "error", err)
				}
			}

			if !fileExistsOnDisk(entry.Path) {
				app.Log.Warn("arquivo não encontrado — removendo do banco", "path", entry.Path, "song_id", entry.SongID)
				if err := app.Queue.RemoveMissingSong(ctx, entry.SongID); err != nil {
					app.Log.Error("removendo música ausente", "error", err)
				}
				if err := app.Queue.EnsureQueue(ctx, genre); err != nil {
					app.Log.Error("ensure queue (retry)", "error", err)
				}
				continue
			}

			selected = entry
			wasRequested = entry.Source == models.SourceRequest
			break
		}

		if selected == nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"music": nil,
				"notification": map[string]string{
					"type": "error", "title": "Nenhuma música encontrada",
					"message": "Não foi possível encontrar um arquivo de música existente.",
				},
			})
			return
		}

		// Flush: pendings anteriores que nunca receberam on_track viram
		// "skipped" (preservando a recém-servida, cujo on_track pode estar
		// chegando agora — ver FlushStalePending). NÃO publica song-changed: essa faixa nunca
		// tocou (ex.: sobrou de um restart do Liquidsoap no deploy), então
		// exibi-la como "tocando agora" mostraria uma música que não está no ar.
		if _, err := app.Queue.FlushStalePending(ctx, genre, selected.QueueEntryID); err != nil {
			app.Log.Error("flush de pending órfã", "error", err, "genre", genre)
		}

		app.Jingles.IncrementSongCounter(genre)

		writeJSON(w, http.StatusOK, musicResponse{
			ID: selected.SongID, Title: selected.Title, Artist: selected.Artist,
			Path: selected.Path, Cover: selected.Cover, WasRequested: wasRequested,
		})
	}
}

// handleMusicStarted: POST /internal/music/started?songId=&genre=&wasRequested=
// chamado pelo callback on_track do Liquidsoap quando a faixa realmente
// começa a tocar — só aqui promovemos pending->current e publicamos
// song-changed via SSE, garantindo que a UI só atualiza quando o ouvinte
// de fato ouve a nova música.
func handleMusicStarted(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		songID, err := strconv.ParseInt(r.URL.Query().Get("songId"), 10, 64)
		if err != nil || songID == 0 {
			http.Error(w, `{"error":"songId ausente ou inválido"}`, http.StatusBadRequest)
			return
		}
		genre := r.URL.Query().Get("genre")
		if genre == "" {
			genre = string(config.DefaultGenre)
		}
		wasRequestedParam := r.URL.Query().Get("wasRequested") == "1"

		confirmed, err := app.Queue.SetCurrent(ctx, queueSetCurrentParams(genre, songID, wasRequestedParam))
		if errors.Is(err, queue.ErrStaleConfirmation) {
			// Duplicada (retry do curl) ou atrasada (on_track de uma faixa
			// já substituída): não mexe na current nem republica o player.
			app.Log.Warn("on_track ignorado: duplicado ou fora de ordem", "song_id", songID, "genre", genre)
			writeJSON(w, http.StatusOK, map[string]bool{"success": true, "ignored": true})
			return
		}
		if err != nil {
			app.Log.Error("set current", "error", err)
			http.Error(w, `{"error":"erro interno"}`, http.StatusInternalServerError)
			return
		}
		if confirmed == nil {
			http.Error(w, `{"error":"música não encontrada"}`, http.StatusNotFound)
			return
		}

		// Promover pending->current libera uma vaga em "scheduled": repõe
		// aqui para que a fila "Próximas" volte a mostrar QueueSize itens
		// imediatamente, em vez de só no próximo poll do Liquidsoap.
		if err := app.Queue.EnsureQueue(ctx, genre); err != nil {
			app.Log.Error("ensure queue (post set-current)", "error", err, "genre", genre)
		}

		// A troca de faixa também move a anterior para "played" (entra em
		// "Últimas") e libera uma vaga nova em "Próximas" — broadcastSongChanged
		// atualiza os três blocos juntos, no mesmo atraso do player.
		broadcastSongChanged(app, components.NowPlaying{
			ID: confirmed.SongID, Title: confirmed.Title, Artist: confirmed.Artist,
			Cover: confirmed.Cover, Genre: confirmed.Genre,
		})

		// Resolução de capa assíncrona (fire-and-forget), só quando a capa
		// ainda é a padrão — protege capas já definidas pelo admin.
		if confirmed.Cover == "" || confirmed.Cover == cover.DefaultCover {
			go resolveCoverAsync(app, confirmed.SongID, confirmed.Path)
		}

		// Resolução de capa de artista assíncrona (fire-and-forget) — só
		// dispara busca de verdade se ainda não houver capa (automática ou
		// manual) e o cooldown já tiver passado; ver artistcover.Resolve.
		if confirmed.Artist != "" {
			go app.ArtistCoverResolver.Resolve(app.backgroundContext(), confirmed.Artist)
		}

		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	}
}

func resolveCoverAsync(app *App, songID int64, audioPath string) {
	ctx := app.backgroundContext()
	resolved, err := cover.ExtractAndSave(audioPath, app.Cfg.CoversDir)
	if err != nil || resolved == "" {
		return
	}
	if err := app.Songs.UpdateCover(ctx, songID, resolved); err != nil {
		app.Log.Error("persistindo capa resolvida", "error", err)
		return
	}
	app.Hub.Broadcast(sse.Event{Name: "song-cover", Data: map[string]any{"id": songID, "cover": resolved}})
}

// broadcastSongChanged renderiza NowPlayingCard (mesmo componente usado no
// render inicial) para HTML e publica via SSE — o cliente faz sse-swap com
// hx-swap="innerHTML" em #now-playing, então o payload já precisa ser
// markup pronto, não JSON.
//
// O evento é nomeado "song-changed-<genre>": o Hub é global e cada rádio
// (geral/gaucha/modão/...) avança sua fila de forma independente, então um
// nome de evento genérico faria o player de quem ouve "geral" trocar de
// música toda vez que QUALQUER outra rádio confirmasse uma faixa. O client
// (sse-swap) assina só o evento da rádio que está tocando naquela página.
//
// O broadcast em si é atrasado por app.Cfg.NowPlayingDelay: o on_track do
// Liquidsoap dispara no instante em que o encoder começa a faixa, mas o
// ouvinte só a escuta depois do burst-on-connect do Icecast + buffer do
// <audio> no navegador. Sem esse atraso o card troca antes do som trocar.
//
// "Últimas" e "Próximas" são publicados no mesmo instante, depois do mesmo
// atraso: antes iam na hora do on_track, e a faixa nova sumia de
// "Próximas" (e a anterior entrava em "Últimas") segundos antes de o
// player trocar. São renderizados só quando o atraso vence, para refletir a
// fila daquele momento.
func broadcastSongChanged(app *App, now components.NowPlaying) {
	var buf bytes.Buffer
	if err := components.NowPlayingCard(now).Render(context.Background(), &buf); err != nil {
		app.Log.Error("renderizando now-playing para SSE", "error", err)
		return
	}
	payload := buf.String()
	eventName := "song-changed-" + now.Genre
	seq := nowPlayingSeqs.next(now.Genre)
	time.AfterFunc(app.Cfg.NowPlayingDelay, func() {
		// Cada AfterFunc roda na sua própria goroutine: dois on_track
		// próximos (skip logo após o início) podiam publicar invertidos e
		// deixar o player na faixa anterior. Só a confirmação mais recente
		// do gênero chega aos clientes.
		if !nowPlayingSeqs.isLatest(now.Genre, seq) {
			return
		}
		app.Hub.Broadcast(sse.Event{Name: eventName, Data: payload})
		ctx := app.backgroundContext()
		broadcastHistoryUpdated(app, ctx, now.Genre)
		broadcastQueueUpdated(app, ctx, now.Genre)
	})
}

// genreSeq numera os song-changed agendados por gênero (ver
// broadcastSongChanged).
type genreSeq struct {
	mu   sync.Mutex
	last map[string]uint64
}

var nowPlayingSeqs = &genreSeq{last: make(map[string]uint64)}

func (g *genreSeq) next(genre string) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last[genre]++
	return g.last[genre]
}

func (g *genreSeq) isLatest(genre string, seq uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last[genre] == seq
}

// broadcastQueueUpdated renderiza o bloco "Próximas" (mesmo componente do
// render inicial da home) e publica via SSE — mantém a fila em tempo real em
// todas as abas abertas nessa rádio sem precisar de poll.
func broadcastQueueUpdated(app *App, ctx context.Context, genre string) {
	queueEntries, err := app.Queue.GetQueue(ctx, genre)
	if err != nil {
		app.Log.Error("consultando fila para broadcast", "error", err, "genre", genre)
		return
	}
	next := buildNextSongList(ctx, app, queueEntries)
	broadcastFragment(app, "queue-updated-"+genre, components.SongListItemsFragment(next, "A fila está sendo preparada.", true))
}

// broadcastHistoryUpdated renderiza o bloco "Últimas" e publica via SSE —
// disparado sempre que uma faixa nova é confirmada (a anterior acabou de
// virar "played").
func broadcastHistoryUpdated(app *App, ctx context.Context, genre string) {
	last, err := fetchRecentlyPlayed(ctx, app, genre, 10)
	if err != nil {
		app.Log.Error("consultando histórico para broadcast", "error", err, "genre", genre)
		return
	}
	broadcastFragment(app, "history-updated-"+genre, components.SongListItemsFragment(last, "Ainda não há histórico nesta stream.", false))
}

// broadcastTop10Updated renderiza o bloco "Top 10" e publica via SSE. Ao
// contrário dos outros dois blocos, o ranking não é por gênero (soma pedidos
// de todas as rádios), então o evento é único ("top10-updated") e atualiza a
// home de qualquer rádio que esteja aberta.
func broadcastTop10Updated(app *App, ctx context.Context) {
	topSongs, err := app.Songs.ListTopRequested(ctx, 10)
	if err != nil {
		app.Log.Error("consultando top 10 para broadcast", "error", err)
		return
	}
	top10 := buildTop10List(topSongs)
	broadcastFragment(app, "top10-updated", components.TopRequestItemsFragment(top10, "Ainda não há pedidos suficientes."))
}

func broadcastFragment(app *App, eventName string, comp templ.Component) {
	var buf bytes.Buffer
	if err := comp.Render(context.Background(), &buf); err != nil {
		app.Log.Error("renderizando fragmento para SSE", "error", err, "event", eventName)
		return
	}
	app.Hub.Broadcast(sse.Event{Name: eventName, Data: buf.String()})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
