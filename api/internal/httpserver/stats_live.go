package httpserver

// Tempo real de /admin/estatisticas (SSE). O painel "Ao vivo" vai pronto em
// HTML, igual para todos; das tabelas vai só o aviso de que mudaram, porque
// cada administrador está numa página e numa busca diferentes.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/somdomato/somdomato/api/internal/sse"
	"github.com/somdomato/somdomato/api/models"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

const (
	statsLiveInterval = 3 * time.Second
	// As tabelas contam e buscam em access_sessions: ritmo menor, para não
	// disputar com o Liquidsoap o único núcleo da VPS.
	statsTablesInterval = 6 * time.Second
	// Mesmo sem acesso novo, alguém pode ter saído.
	statsTablesMaxAge = 30 * time.Second
	// A permissão só é conferida ao conectar; o navegador reconecta sozinho.
	statsStreamMaxAge = 15 * time.Minute
)

func (app *App) liveStats(ctx context.Context) (models.LiveStats, error) {
	live, err := app.Analytics.Live(ctx, statsLivePages)
	for g, c := range app.Listeners.Current().Genres {
		live.Listeners[g] = int64(c.Now)
	}
	return live, err
}

func (app *App) liveStatsHTML(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	live, err := app.liveStats(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	err = admintpl.LiveStats(live).Render(ctx, &b)
	return b.String(), err
}

func (app *App) notifyBans() { app.StatsHub.Broadcast(sse.Event{Name: "bans", Data: "mudou"}) }

// RunStatsLive publica as mudanças. Sem ninguém com o painel aberto, não faz
// consulta nenhuma.
func (app *App) RunStatsLive(ctx context.Context) {
	app.Access.OnPushChange(app.notifyBans)
	t := time.NewTicker(statsLiveInterval)
	defer t.Stop()

	last, failing := "", false
	var tablesAt time.Time
	kinds := []models.AccessKind{models.AccessSite, models.AccessStream}
	seen := map[models.AccessKind]uint64{}
	sentAt := map[models.AccessKind]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if app.StatsHub.Len() == 0 {
			continue
		}
		html, err := app.liveStatsHTML(ctx)
		if err != nil {
			if !failing && ctx.Err() == nil {
				app.logStatsErr("ao vivo", err)
			}
		} else if html != last {
			last = html
			app.StatsHub.Broadcast(sse.Event{Name: "ao-vivo", Data: html})
		}
		failing = err != nil

		now := time.Now()
		if now.Sub(tablesAt) < statsTablesInterval {
			continue
		}
		tablesAt = now
		for _, k := range kinds {
			if n := app.Access.Changes(k); n != seen[k] || now.Sub(sentAt[k]) >= statsTablesMaxAge {
				seen[k], sentAt[k] = n, now
				app.StatsHub.Broadcast(sse.Event{Name: "acessos-" + string(k), Data: "mudou"})
			}
		}
		// Com o painel aberto, a lista de ouvintes também anda mais rápido.
		app.Access.PollNow()
	}
}

func handleAdminStatsEvents(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), statsStreamMaxAge)
		defer cancel()
		app.StatsHub.Serve(w, r.WithContext(ctx), func() []sse.Event {
			html, err := app.liveStatsHTML(ctx)
			if err != nil {
				app.logStatsErr("ao vivo", err)
				return nil
			}
			return []sse.Event{{Name: "ao-vivo", Data: html}}
		})
	}
}

// handleAdminBans devolve só a lista e a situação de cada camada, para não
// apagar o formulário que alguém esteja preenchendo.
func handleAdminBans(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		render(w, admintpl.BansList(loadBansView(app, w, r)))
	}
}
