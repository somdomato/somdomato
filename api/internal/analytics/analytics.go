// Package analytics registra visitas/cliques por página, quem está online
// agora e o histórico de ouvintes por rádio, usado pelo painel
// /admin/estatisticas. Sem dependências externas: agregações rodam no
// Postgres, gráficos são SVG renderizado no servidor (ver
// web/templates/pages/admin/charts.go) — zero JS de terceiros, baixo
// overhead na VPS.
package analytics

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/models"
)

// OnlineWindow: um visitante é considerado "online agora" se seu último
// pageview/heartbeat foi há menos que isso. O heartbeat do cliente
// (static/js/analytics.js) roda a cada 20s, então 60s cobre uma falha de
// rede isolada sem marcar todo mundo como offline.
const OnlineWindow = 60 * time.Second

type Store struct {
	pool *pgxpool.Pool

	// clicks é o total de pageviews (page_events) exibido no rodapé:
	// contado uma vez no boot (LoadTotalClicks) e incrementado a cada
	// Track, para não rodar COUNT(*) na tabela a cada página renderizada.
	// clicksLoaded fica false até a contagem inicial terminar.
	clicks       atomic.Int64
	clicksLoaded atomic.Bool
}

// LoadTotalClicks conta os pageviews já gravados e soma aos registrados
// desde o boot. Chamado uma vez, em background, ao subir o servidor.
func (s *Store) LoadTotalClicks(ctx context.Context) error {
	var n int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM page_events`).Scan(&n); err != nil {
		return err
	}
	// Os Track feitos durante o COUNT já entraram em s.clicks; os que
	// caíram dentro do snapshot do COUNT podem contar duas vezes — erro
	// desprezível para um contador de vitrine.
	s.clicks.Add(n)
	s.clicksLoaded.Store(true)
	return nil
}

// TotalClicks devolve o total de pageviews e se a contagem inicial já foi
// carregada (antes disso o número estaria subestimado).
func (s *Store) TotalClicks() (int64, bool) {
	return s.clicks.Load(), s.clicksLoaded.Load()
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Track registra um pageview e marca o visitante como online naquela
// página — chamado pelos handlers das páginas públicas (ver
// httpserver/analytics.go).
func (s *Store) Track(ctx context.Context, visitorID, path string) error {
	now := time.Now()
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO page_events (visitor_id, path, created_at) VALUES ($1, $2, $3)`,
		visitorID, path, now); err != nil {
		return err
	}
	s.clicks.Add(1)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO online_visitors (visitor_id, path, last_seen) VALUES ($1, $2, $3)
		ON CONFLICT (visitor_id) DO UPDATE SET path = EXCLUDED.path, last_seen = EXCLUDED.last_seen`,
		visitorID, path, now)
	return err
}

// Ping só atualiza o "online agora" (heartbeat) — não conta como um novo
// clique/visita, só mantém o visitante marcado enquanto a aba fica aberta.
func (s *Store) Ping(ctx context.Context, visitorID, path string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO online_visitors (visitor_id, path, last_seen) VALUES ($1, $2, now())
		ON CONFLICT (visitor_id) DO UPDATE SET path = EXCLUDED.path, last_seen = EXCLUDED.last_seen`,
		visitorID, path)
	return err
}

// RecordInstall registra a instalação do app por um visitante. Só a primeira
// conta: o cliente pode avisar de novo a cada abertura.
func (s *Store) RecordInstall(ctx context.Context, visitorID, platform string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO pwa_installs (visitor_id, platform) VALUES ($1, $2)
		ON CONFLICT (visitor_id) DO NOTHING`, visitorID, platform)
	return err
}

// RecordListenerSample grava uma amostra de ouvintes por gênero — chamado
// periodicamente a partir do polling do Icecast já existente (ver
// cmd/server/main.go).
func (s *Store) RecordListenerSample(ctx context.Context, genre string, listeners int) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO stream_listener_samples (genre, listeners) VALUES ($1, $2)`, genre, listeners)
	return err
}

// --- Consultas do painel ----------------------------------------------------
//
// Todas as janelas são semiabertas [from, to). Buckets e dias são calculados
// no fuso models.StatsTimeZone via AT TIME ZONE, que devolve timestamps
// "sem fuso" — convertidos de volta com models.WallClock.

const tz = models.StatsTimeZone

// FirstEvent devolve o primeiro registro (pageview ou amostra de ouvintes),
// usado como início do período "tudo". Zero se não houver dados.
func (s *Store) FirstEvent(ctx context.Context) (time.Time, error) {
	var t *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT LEAST((SELECT MIN(created_at) FROM page_events),
		             (SELECT MIN(sampled_at) FROM stream_listener_samples))`).Scan(&t)
	if err != nil || t == nil {
		return time.Time{}, err
	}
	return *t, nil
}

// Totals calcula os KPIs de uma janela.
func (s *Store) Totals(ctx context.Context, from, to time.Time) (models.AnalyticsTotals, error) {
	var t models.AnalyticsTotals
	if !to.After(from) {
		return t, nil
	}
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT visitor_id), COUNT(*)
		FROM page_events WHERE created_at >= $1 AND created_at < $2`, from, to).
		Scan(&t.Visitors, &t.Pageviews)
	if err != nil {
		return t, err
	}

	// Novos = visitantes do período sem nenhum evento anterior a "from"
	// (usa o índice page_events_visitor_created_idx).
	err = s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM (
			SELECT DISTINCT visitor_id FROM page_events
			WHERE created_at >= $1 AND created_at < $2
		) r
		WHERE NOT EXISTS (
			SELECT 1 FROM page_events p
			WHERE p.visitor_id = r.visitor_id AND p.created_at < $1
		)`, from, to).Scan(&t.NewVisitors)
	if err != nil {
		return t, err
	}

	// Ouvintes: soma das rádios por minuto (uma amostra por minuto, ver
	// cmd/server/main.go) → média, pico e horas ouvidas.
	var peakAt *time.Time
	err = s.pool.QueryRow(ctx, `
		WITH m AS (
			SELECT date_trunc('minute', sampled_at) AS t, SUM(listeners) AS s
			FROM stream_listener_samples
			WHERE sampled_at >= $1 AND sampled_at < $2
			GROUP BY 1
		)
		SELECT COALESCE(AVG(s), 0)::float8,
		       COALESCE(MAX(s), 0)::bigint,
		       (SELECT t FROM m ORDER BY s DESC, t DESC LIMIT 1),
		       COALESCE(SUM(s), 0)::float8 / 60
		FROM m`, from, to).Scan(&t.AvgListeners, &t.PeakListeners, &peakAt, &t.ListenerHours)
	if peakAt != nil {
		t.PeakAt = *peakAt
	}
	return t, err
}

// InstallStats conta as instalações do app por plataforma: no período, no
// período anterior (zero se não houver) e no total.
func (s *Store) InstallStats(ctx context.Context, r models.StatsRange) (models.InstallStats, error) {
	prevFrom, prevTo := r.PrevFrom, r.PrevTo
	if !r.HasPrev() {
		prevFrom, prevTo = r.From, r.From
	}
	rows, err := s.pool.Query(ctx, `
		SELECT platform,
		       COUNT(*) FILTER (WHERE created_at >= $1 AND created_at < $2),
		       COUNT(*) FILTER (WHERE created_at >= $3 AND created_at < $4),
		       COUNT(*)
		FROM pwa_installs GROUP BY platform`, r.From, r.To, prevFrom, prevTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := models.InstallStats{}
	for rows.Next() {
		var platform string
		var c models.InstallCount
		if err := rows.Scan(&platform, &c.Period, &c.Prev, &c.Total); err != nil {
			return nil, err
		}
		out[platform] = c
	}
	return out, rows.Err()
}

var pageSortSQL = map[models.PageSort]string{
	models.SortClicks: "cur.c DESC, cur.path",
	models.SortVisits: "cur.v DESC, cur.c DESC, cur.path",
	models.SortOnline: "COALESCE(onl.c, 0) DESC, cur.c DESC, cur.path",
	models.SortGrowth: "(cur.c - COALESCE(prev.c, 0)) DESC, cur.c DESC, cur.path",
	models.SortPath:   "cur.path",
}

// likePattern escapa curingas do ILIKE para uma busca literal por trecho.
func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// PageStats lista visitas/cliques por página, com os cliques do período
// anterior (para a variação) e quem está online agora em cada uma. limit
// <= 0 devolve tudo (exportação CSV).
func (s *Store) PageStats(ctx context.Context, r models.StatsRange, search string, sort models.PageSort, limit, offset int) ([]models.PageStat, error) {
	order, ok := pageSortSQL[sort]
	if !ok {
		order = pageSortSQL[models.SortClicks]
	}
	prevFrom, prevTo := r.PrevFrom, r.PrevTo
	if !r.HasPrev() {
		prevFrom, prevTo = r.From, r.From
	}
	if limit <= 0 {
		limit = 1 << 30
	}
	rows, err := s.pool.Query(ctx, `
		WITH cur AS (
			SELECT path, COUNT(DISTINCT visitor_id) AS v, COUNT(*) AS c
			FROM page_events
			WHERE created_at >= $1 AND created_at < $2 AND path ILIKE $5
			GROUP BY path
		), prev AS (
			SELECT path, COUNT(*) AS c FROM page_events
			WHERE created_at >= $3 AND created_at < $4 AND path ILIKE $5
			GROUP BY path
		), onl AS (
			SELECT path, COUNT(*) AS c FROM online_visitors
			WHERE last_seen >= $6 GROUP BY path
		)
		SELECT cur.path, cur.v, cur.c, COALESCE(onl.c, 0), COALESCE(prev.c, 0)
		FROM cur
		LEFT JOIN prev ON prev.path = cur.path
		LEFT JOIN onl ON onl.path = cur.path
		ORDER BY `+order+`
		LIMIT $7 OFFSET $8`,
		r.From, r.To, prevFrom, prevTo, likePattern(search), time.Now().Add(-OnlineWindow), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.PageStat
	for rows.Next() {
		var p models.PageStat
		if err := rows.Scan(&p.Path, &p.Visits, &p.Clicks, &p.Online, &p.PrevClicks); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CountPages conta as páginas distintas com eventos no período (e que
// batem com a busca) — total da tabela paginada de PageStats.
func (s *Store) CountPages(ctx context.Context, r models.StatsRange, search string) (int, error) {
	var total int
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT path) FROM page_events
		WHERE created_at >= $1 AND created_at < $2 AND path ILIKE $3`,
		r.From, r.To, likePattern(search)).Scan(&total)
	return total, err
}

// VisitSeries devolve visitas/cliques por bucket, com todos os buckets da
// janela preenchidos (zeros incluídos) para o eixo X ser contínuo.
func (s *Store) VisitSeries(ctx context.Context, from, to time.Time, unit models.Granularity) ([]models.VisitPoint, error) {
	if !to.After(from) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		WITH agg AS (
			SELECT date_trunc($1::text, created_at AT TIME ZONE $4::text) AS b,
			       COUNT(DISTINCT visitor_id) AS v, COUNT(*) AS c
			FROM page_events WHERE created_at >= $2 AND created_at < $3
			GROUP BY 1
		)
		SELECT g, COALESCE(agg.v, 0), COALESCE(agg.c, 0)
		FROM generate_series(
			date_trunc($1::text, $2::timestamptz AT TIME ZONE $4::text),
			($3::timestamptz AT TIME ZONE $4::text) - interval '1 microsecond',
			('1 ' || $1::text)::interval
		) AS g
		LEFT JOIN agg ON agg.b = g
		ORDER BY g`, string(unit), from, to, tz)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.VisitPoint
	for rows.Next() {
		var p models.VisitPoint
		if err := rows.Scan(&p.Bucket, &p.Visits, &p.Clicks); err != nil {
			return nil, err
		}
		p.Bucket = models.WallClock(p.Bucket)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListenerSeries devolve a média de ouvintes por rádio e bucket (só os
// buckets com amostra; o alinhamento é feito pelos buckets de VisitSeries).
func (s *Store) ListenerSeries(ctx context.Context, from, to time.Time, unit models.Granularity) ([]models.ListenerPoint, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT date_trunc($1::text, sampled_at AT TIME ZONE $4::text) AS b, genre, AVG(listeners)::float8
		FROM stream_listener_samples WHERE sampled_at >= $2 AND sampled_at < $3
		GROUP BY 1, 2 ORDER BY 1`, string(unit), from, to, tz)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ListenerPoint
	for rows.Next() {
		var p models.ListenerPoint
		if err := rows.Scan(&p.Bucket, &p.Genre, &p.Listeners); err != nil {
			return nil, err
		}
		p.Bucket = models.WallClock(p.Bucket)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Heatmap conta visitantes únicos por dia da semana × hora.
func (s *Store) Heatmap(ctx context.Context, from, to time.Time) ([]models.HeatCell, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT EXTRACT(ISODOW FROM created_at AT TIME ZONE $3::text)::int,
		       EXTRACT(HOUR FROM created_at AT TIME ZONE $3::text)::int,
		       COUNT(DISTINCT visitor_id)
		FROM page_events WHERE created_at >= $1 AND created_at < $2
		GROUP BY 1, 2`, from, to, tz)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.HeatCell
	for rows.Next() {
		var c models.HeatCell
		if err := rows.Scan(&c.Weekday, &c.Hour, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GenreStats resume a audiência de cada rádio na janela.
func (s *Store) GenreStats(ctx context.Context, from, to time.Time) (map[string]models.GenreListenerStat, error) {
	out := map[string]models.GenreListenerStat{}
	if !to.After(from) {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT genre, AVG(listeners)::float8, MAX(listeners)::bigint, SUM(listeners)::float8 / 60
		FROM stream_listener_samples WHERE sampled_at >= $1 AND sampled_at < $2
		GROUP BY genre`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var g models.GenreListenerStat
		if err := rows.Scan(&g.Genre, &g.Avg, &g.Peak, &g.Hours); err != nil {
			return nil, err
		}
		out[g.Genre] = g
	}
	return out, rows.Err()
}

// TopDays devolve os dias com mais visitantes na janela.
func (s *Store) TopDays(ctx context.Context, from, to time.Time, limit int) ([]models.DayStat, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT date_trunc('day', created_at AT TIME ZONE $3::text), COUNT(DISTINCT visitor_id), COUNT(*)
		FROM page_events WHERE created_at >= $1 AND created_at < $2
		GROUP BY 1 ORDER BY 2 DESC, 3 DESC, 1 DESC LIMIT $4`, from, to, tz, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.DayStat
	for rows.Next() {
		var d models.DayStat
		if err := rows.Scan(&d.Day, &d.Visitors, &d.Pageviews); err != nil {
			return nil, err
		}
		d.Day = models.WallClock(d.Day)
		out = append(out, d)
	}
	return out, rows.Err()
}

const monthsCTE = `
	WITH v AS (
		SELECT date_trunc('month', created_at AT TIME ZONE $1::text) AS m,
		       COUNT(DISTINCT visitor_id) AS vis, COUNT(*) AS pv
		FROM page_events GROUP BY 1
	), l AS (
		SELECT date_trunc('month', sampled_at AT TIME ZONE $1::text) AS m,
		       SUM(listeners)::float8 / 60 AS hrs
		FROM stream_listener_samples GROUP BY 1
	), months AS (
		SELECT m FROM v UNION SELECT m FROM l
	)`

// MonthHistory devolve o histórico mês a mês (mais recente primeiro). Traz
// limit+1 linhas quando existir, para a última da página também ter com
// quem comparar.
func (s *Store) MonthHistory(ctx context.Context, limit, offset int) ([]models.MonthStat, error) {
	rows, err := s.pool.Query(ctx, monthsCTE+`
		SELECT months.m, COALESCE(v.vis, 0), COALESCE(v.pv, 0), COALESCE(l.hrs, 0)
		FROM months
		LEFT JOIN v ON v.m = months.m
		LEFT JOIN l ON l.m = months.m
		ORDER BY months.m DESC
		LIMIT $2 OFFSET $3`, tz, limit+1, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.MonthStat
	for rows.Next() {
		var m models.MonthStat
		if err := rows.Scan(&m.Month, &m.Visitors, &m.Pageviews, &m.ListenerHours); err != nil {
			return nil, err
		}
		m.Month = models.WallClock(m.Month)
		out = append(out, m)
	}
	return out, rows.Err()
}

// CountMonths conta os meses com algum dado (paginação do histórico).
func (s *Store) CountMonths(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, monthsCTE+` SELECT COUNT(*) FROM months`, tz).Scan(&n)
	return n, err
}

// Live devolve quem está online agora (total e por página). Os
// ouvintes de cada rádio vêm de listeners.Tracker.
func (s *Store) Live(ctx context.Context, maxPages int) (models.LiveStats, error) {
	live := models.LiveStats{Listeners: map[string]int64{}}
	since := time.Now().Add(-OnlineWindow)
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM online_visitors WHERE last_seen >= $1`, since).Scan(&live.Online); err != nil {
		return live, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT path, COUNT(*) FROM online_visitors WHERE last_seen >= $1
		GROUP BY path ORDER BY 2 DESC, 1 LIMIT $2`, since, maxPages)
	if err != nil {
		return live, err
	}
	for rows.Next() {
		var p models.PageOnline
		if err := rows.Scan(&p.Path, &p.Count); err != nil {
			rows.Close()
			return live, err
		}
		live.Pages = append(live.Pages, p)
	}
	rows.Close()
	return live, rows.Err()
}
