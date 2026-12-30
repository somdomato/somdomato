package httpserver

// Tempo real de /admin/musicas (SSE). Vai só o aviso de que a lista mudou:
// cada administrador está numa página, busca e ordenação diferentes, e o
// admin.js recarrega a tabela no estado em que ela está.

import (
	"context"
	"net/http"
	"time"

	"github.com/somdomato/somdomato/api/internal/sse"
)

const songsLiveInterval = 3 * time.Second

// RunSongsLive publica as mudanças da lista de músicas. Sem ninguém com a
// tela aberta, não faz consulta nenhuma.
func (app *App) RunSongsLive(ctx context.Context) {
	t := time.NewTicker(songsLiveInterval)
	defer t.Stop()

	last, failing := "", false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if app.SongsHub.Len() == 0 {
			continue
		}
		qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		version, err := app.Songs.AdminListVersion(qctx)
		cancel()
		if err != nil {
			if !failing && ctx.Err() == nil {
				app.Log.Error("músicas em tempo real", "error", err)
			}
		} else if version != last {
			last = version
			app.SongsHub.Broadcast(sse.Event{Name: "musicas", Data: "mudou"})
		}
		failing = err != nil
	}
}

func handleAdminSongsEvents(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// A permissão só é conferida ao conectar (ver statsStreamMaxAge).
		ctx, cancel := context.WithTimeout(r.Context(), statsStreamMaxAge)
		defer cancel()
		app.SongsHub.Serve(w, r.WithContext(ctx), nil)
	}
}
