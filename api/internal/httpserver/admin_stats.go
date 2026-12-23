package httpserver

// Painel /admin/estatisticas: filtros persistentes (cookie), KPIs com
// comparação ao período anterior, gráficos interativos, mapa de calor,
// tabelas paginadas e exportação CSV.

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/models"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

const (
	// statsFilterCookie guarda o último estado da tela (período, busca,
	// ordenação, paginação…) para que /admin/estatisticas abra como foi
	// deixada, mesmo vindo do menu lateral.
	statsFilterCookie  = "sdm_stats_filtros"
	statsMonthsPerPage = 12
	statsTopDays       = 5
	statsLivePages     = 4
)

// statsFilterFromRequest lê o filtro da URL ou, se ela vier sem parâmetros,
// do cookie salvo na última visita.
func statsFilterFromRequest(r *http.Request) admintpl.StatsFilter {
	q := r.URL.Query()
	if len(q) == 0 {
		if c, err := r.Cookie(statsFilterCookie); err == nil {
			if raw, err := url.QueryUnescape(c.Value); err == nil {
				if v, err := url.ParseQuery(raw); err == nil {
					q = v
				}
			}
		}
	}
	return admintpl.ParseStatsFilter(q)
}

// saveStatsFilterCookie grava o estado final (com a paginação já ajustada
// aos totais reais) para a próxima visita.
func saveStatsFilterCookie(w http.ResponseWriter, app *App, f admintpl.StatsFilter) {
	http.SetCookie(w, &http.Cookie{
		Name:     statsFilterCookie,
		Value:    url.QueryEscape(f.Values().Encode()),
		Path:     "/admin",
		HttpOnly: true,
		Secure:   app.Cfg.IsProduction(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((365 * 24 * time.Hour).Seconds()),
	})
}

func clearStatsFilterCookie(w http.ResponseWriter, app *App) {
	http.SetCookie(w, &http.Cookie{
		Name: statsFilterCookie, Value: "", Path: "/admin", MaxAge: -1,
		HttpOnly: true, Secure: app.Cfg.IsProduction(), SameSite: http.SameSiteLaxMode,
	})
}

func resolveStatsRange(ctx context.Context, app *App, f admintpl.StatsFilter) models.StatsRange {
	var first time.Time
	if f.Period == models.PeriodAll {
		var err error
		if first, err = app.Analytics.FirstEvent(ctx); err != nil {
			app.Log.Error("carregando primeiro evento das estatísticas", "error", err)
		}
	}
	from, to := f.CustomDates()
	return models.ResolveRange(f.Period, from, to, f.Gran, time.Now(), first)
}

// parallel roda as cargas independentes do painel ao mesmo tempo.
// statsMaxConcurrent limita quantas consultas do painel rodam ao mesmo
// tempo. A VPS tem um único núcleo, dividido com o Liquidsoap: disparar as
// ~15 agregações de uma vez (cada uma de 0,5–1s de CPU sobre
// stream_listener_samples) saturava a máquina por ~7s, e as cinco rádios
// logavam "We must catchup" juntas — a stream travava para os ouvintes
// sempre que alguém abria /admin/estatisticas.
const statsMaxConcurrent = 2

func parallel(fns ...func()) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, statsMaxConcurrent)
	for _, fn := range fns {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			fn()
		})
	}
	wg.Wait()
}

func (app *App) logStatsErr(what string, err error) {
	if err != nil {
		app.Log.Error("estatísticas: "+what, "error", err)
	}
}

// loadStatsPages carrega a página atual da tabela por página, ajustando o
// número da página se ele passar do total (ex.: busca mais restrita).
func loadStatsPages(ctx context.Context, app *App, d *admintpl.StatsData) {
	f := &d.Filter
	total, err := app.Analytics.CountPages(ctx, d.Range, f.Query)
	app.logStatsErr("contando páginas", err)
	d.PagesInfo = admintpl.StatsPageInfo{Page: f.Page, PerPage: f.PerPage, Total: total}
	if f.Page > d.PagesInfo.TotalPages() {
		f.Page = d.PagesInfo.TotalPages()
		d.PagesInfo.Page = f.Page
	}
	d.Pages, err = app.Analytics.PageStats(ctx, d.Range, f.Query, f.Sort, f.PerPage, (f.Page-1)*f.PerPage)
	app.logStatsErr("carregando páginas", err)
}

func loadStatsMonths(ctx context.Context, app *App, d *admintpl.StatsData) {
	f := &d.Filter
	total, err := app.Analytics.CountMonths(ctx)
	app.logStatsErr("contando meses", err)
	d.MonthsInfo = admintpl.StatsPageInfo{Page: f.MPage, PerPage: statsMonthsPerPage, Total: total}
	if f.MPage > d.MonthsInfo.TotalPages() {
		f.MPage = d.MonthsInfo.TotalPages()
		d.MonthsInfo.Page = f.MPage
	}
	d.Months, err = app.Analytics.MonthHistory(ctx, statsMonthsPerPage, (f.MPage-1)*statsMonthsPerPage)
	app.logStatsErr("carregando histórico mensal", err)
}

func handleAdminStats(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("redefinir") {
			clearStatsFilterCookie(w, app)
			http.Redirect(w, r, "/admin/estatisticas", http.StatusSeeOther)
			return
		}

		ctx := r.Context()
		d := admintpl.StatsData{Filter: statsFilterFromRequest(r)}
		d.Range = resolveStatsRange(ctx, app, d.Filter)
		rg := d.Range

		// Requisições htmx pedem só o trecho alvo: a tabela de páginas e o
		// histórico mensal paginam sem recarregar (nem rolar) o resto.
		target := ""
		if isHXRequest(r) {
			target = r.Header.Get("HX-Target")
		}

		switch target {
		case "stats-pages-body":
			parallel(
				func() {
					var err error
					d.Totals, err = app.Analytics.Totals(ctx, rg.From, rg.To)
					app.logStatsErr("carregando totais", err)
				},
				func() { loadStatsPages(ctx, app, &d) },
			)
		case "stats-months-body":
			loadStatsMonths(ctx, app, &d)
		default:
			loadFullStats(ctx, app, &d)
		}

		saveStatsFilterCookie(w, app, d.Filter)

		if target != "" {
			w.Header().Set("HX-Push-Url", d.Filter.URL())
			var main templ.Component
			switch target {
			case "stats-pages-body":
				main = admintpl.PagesBody(d)
			case "stats-months-body":
				main = admintpl.MonthsBody(d)
			default:
				main = admintpl.StatsContent(d)
			}
			render(w, templ.Join(main, admintpl.StatsStateInputsOOB(d.Filter)))
			return
		}
		player := buildPlayerData(ctx, app, config.DefaultGenre)
		d.Bans = loadBansView(app, w, r)
		d.StreamReady = app.Cfg.IcecastAdminPassword != ""
		render(w, admintpl.Stats(d, &player))
	}
}

func loadFullStats(ctx context.Context, app *App, d *admintpl.StatsData) {
	rg := d.Range
	f := d.Filter
	a := app.Analytics
	var err1, err2, err3, err4, err5, err6, err7, err8, err9, err10, err11 error

	parallel(
		func() { d.Totals, err1 = a.Totals(ctx, rg.From, rg.To) },
		func() {
			if rg.HasPrev() {
				d.PrevTotals, err2 = a.Totals(ctx, rg.PrevFrom, rg.PrevTo)
			}
		},
		func() { d.VisitSeries, err3 = a.VisitSeries(ctx, rg.From, rg.To, rg.Unit) },
		func() {
			if f.Compare && rg.HasPrev() {
				d.PrevVisitSeries, err4 = a.VisitSeries(ctx, rg.PrevFrom, rg.PrevTo, rg.Unit)
			}
		},
		func() { d.ListenSeries, err5 = a.ListenerSeries(ctx, rg.From, rg.To, rg.Unit) },
		func() {
			if f.Compare && f.Radio != "" && rg.HasPrev() {
				d.PrevListenSeries, err6 = a.ListenerSeries(ctx, rg.PrevFrom, rg.PrevTo, rg.Unit)
			}
		},
		func() { d.Heatmap, err7 = a.Heatmap(ctx, rg.From, rg.To) },
		func() { d.GenreStats, err8 = a.GenreStats(ctx, rg.From, rg.To) },
		func() {
			if rg.HasPrev() {
				d.PrevGenreStats, err9 = a.GenreStats(ctx, rg.PrevFrom, rg.PrevTo)
			}
		},
		func() { d.TopDays, err10 = a.TopDays(ctx, rg.From, rg.To, statsTopDays) },
		func() { d.Live, err11 = a.Live(ctx, statsLivePages) },
		func() { loadStatsPages(ctx, app, d) },
		func() { loadStatsMonths(ctx, app, d) },
	)

	for _, e := range []struct {
		what string
		err  error
	}{
		{"totais", err1}, {"totais anteriores", err2}, {"série de visitas", err3},
		{"série de visitas anterior", err4}, {"série de ouvintes", err5},
		{"série de ouvintes anterior", err6}, {"mapa de calor", err7},
		{"audiência por rádio", err8}, {"audiência por rádio anterior", err9},
		{"dias mais movimentados", err10}, {"ao vivo", err11},
	} {
		app.logStatsErr(e.what, e.err)
	}
}

// handleAdminStatsLive devolve só o painel "Ao vivo" (polling de 20s).
func handleAdminStatsLive(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		live, err := app.Analytics.Live(r.Context(), statsLivePages)
		app.logStatsErr("ao vivo", err)
		render(w, admintpl.LiveStats(live))
	}
}

// handleAdminStatsCSV exporta a tabela por página (todas as linhas) com os
// filtros atuais.
func handleAdminStatsCSV(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		f := admintpl.ParseStatsFilter(r.URL.Query())
		rg := resolveStatsRange(ctx, app, f)

		var totals models.AnalyticsTotals
		var pages []models.PageStat
		var errT, errP error
		parallel(
			func() { totals, errT = app.Analytics.Totals(ctx, rg.From, rg.To) },
			func() { pages, errP = app.Analytics.PageStats(ctx, rg, f.Query, f.Sort, 0, 0) },
		)
		app.logStatsErr("CSV: totais", errT)
		if errP != nil {
			app.logStatsErr("CSV: páginas", errP)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}

		name := fmt.Sprintf("estatisticas-paginas-%s_%s.csv",
			rg.From.In(models.StatsLocation).Format("20060102"),
			rg.To.Add(-time.Second).In(models.StatsLocation).Format("20060102"))
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		_, _ = w.Write([]byte("\xEF\xBB\xBF")) // BOM: Excel abre acentos corretamente

		cw := csv.NewWriter(w)
		cw.Comma = ';' // separador padrão do Excel pt-BR
		header := []string{"Caminho", "Visitantes", "Cliques", "Participação (%)", "Online agora"}
		if rg.HasPrev() {
			header = append(header, "Cliques no período anterior")
		}
		_ = cw.Write(header)
		for _, p := range pages {
			share := 0.0
			if totals.Pageviews > 0 {
				share = float64(p.Clicks) / float64(totals.Pageviews) * 100
			}
			row := []string{
				p.Path,
				strconv.FormatInt(p.Visits, 10),
				strconv.FormatInt(p.Clicks, 10),
				strings.Replace(strconv.FormatFloat(share, 'f', 2, 64), ".", ",", 1),
				strconv.FormatInt(p.Online, 10),
			}
			if rg.HasPrev() {
				row = append(row, strconv.FormatInt(p.PrevClicks, 10))
			}
			_ = cw.Write(row)
		}
		cw.Flush()
	}
}
