// Package access registra quem visita o site e quem ouve a stream (IP,
// agente, navegador, sistema e região) e aplica os banimentos por IP, faixa,
// região ou agente. Alimenta a seção "Acessos" de /admin/estatisticas.
package access

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/models"
)

const (
	// onlineWindow: mesmo critério do "online agora" (analytics.OnlineWindow);
	// cobre três batidas do heartbeat do site e quatro leituras do Icecast.
	onlineWindow = 60 * time.Second
	// siteSessionGap: parado por mais que isso, o visitante abre outra sessão.
	siteSessionGap = 30 * time.Minute
	// retention: IP é dado pessoal, não fica guardado para sempre. Seis meses
	// é o prazo do art. 15 do Marco Civil da Internet.
	retention = 180 * 24 * time.Hour

	maxUserAgent = 512
	maxNicks     = 10 // apelidos guardados por sessão
)

type Service struct {
	Geo   *Geo
	pool  *pgxpool.Pool
	log   *slog.Logger
	rules atomic.Pointer[[]rule]

	icecastURL, icecastPassword string
	poll                        chan struct{}

	push pusher

	// Contadores de mudança, lidos pelo painel em tempo real.
	siteChanges, streamChanges atomic.Uint64
}

func (s *Service) changed(kind models.AccessKind) {
	if kind == models.AccessStream {
		s.streamChanges.Add(1)
	} else {
		s.siteChanges.Add(1)
	}
}

// Changes cresce a cada acesso registrado do tipo: valor igual, nada novo.
func (s *Service) Changes(kind models.AccessKind) uint64 {
	if kind == models.AccessStream {
		return s.streamChanges.Load()
	}
	return s.siteChanges.Load()
}

// New monta o serviço. icecastURL é a raiz do Icecast (sem caminho); sem
// senha de admin a parte da stream fica desligada.
func New(pool *pgxpool.Pool, geo *Geo, icecastURL, icecastPassword string, log *slog.Logger) *Service {
	return &Service{
		Geo: geo, pool: pool, log: log,
		icecastURL: strings.TrimRight(icecastURL, "/"), icecastPassword: icecastPassword,
		poll: make(chan struct{}, 1),
		push: pusher{wake: make(chan struct{}, 1)},
	}
}

// Run mantém a base GeoLite2, a leitura do Icecast e a limpeza do histórico.
func (s *Service) Run(ctx context.Context) {
	go s.Geo.Run(ctx)
	go s.runStream(ctx)
	go s.runPush(ctx)
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		if _, err := s.pool.Exec(ctx, `DELETE FROM access_sessions WHERE last_seen_at < $1`, time.Now().Add(-retention)); err != nil && ctx.Err() == nil {
			s.log.Error("limpando histórico de acessos", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// truncate corta em limite de bytes sem partir caractere e remove o que o
// Postgres recusa (UTF-8 inválido e NUL) — User-Agent vem do cliente.
func truncate(s string, n int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// SiteHit é um pageview (Click), um heartbeat ou um apelido informado pelo chat.
type SiteHit struct {
	VisitorID string
	Returned  bool // o cliente mandou o cookie de volta
	IP        netip.Addr
	UserAgent string
	Path      string // vazio = mantém a última página
	Click     bool
	Nick      string // apelido em uso no chat, se informado
}

// RecordSite estende a sessão aberta do visitante ou começa outra.
func (s *Service) RecordSite(ctx context.Context, h SiteHit) error {
	if !h.IP.IsValid() {
		return nil
	}
	ip := h.IP.Unmap().WithZone("")
	ua := truncate(h.UserAgent, maxUserAgent)
	path := truncate(h.Path, maxUserAgent)
	visitor := truncate(h.VisitorID, 128)
	nick := truncate(h.Nick, 64)
	hits := 0
	if h.Click {
		hits = 1
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// O pageview e o primeiro heartbeat chegam quase juntos: sem a trava,
		// cada um abriria uma sessão.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "access:"+ip.String()+ua); err != nil {
			return err
		}
		// Quem não devolve cookie (robô) reaproveita a sessão ainda não
		// confirmada do mesmo IP e agente, em vez de abrir uma por requisição.
		var id int64
		err := tx.QueryRow(ctx, `
			UPDATE access_sessions SET
				client_key = $1, confirmed = confirmed OR $2,
				target = COALESCE(NULLIF($3, ''), target), hits = hits + $4, last_seen_at = now()
			WHERE id = (
				SELECT id FROM access_sessions
				WHERE kind = 'site' AND ip = $5 AND user_agent = $6 AND last_seen_at > $7
				  AND (client_key = $1 OR (NOT $2 AND NOT confirmed))
				ORDER BY last_seen_at DESC LIMIT 1)
			RETURNING id`,
			visitor, h.Returned, path, hits, ip, ua, time.Now().Add(-siteSessionGap)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			browser, os := ParseUserAgent(ua)
			l := s.Geo.Lookup(ip)
			// A sessão nova herda os apelidos da anterior do mesmo visitante.
			err = tx.QueryRow(ctx, `
				INSERT INTO access_sessions (kind, client_key, confirmed, ip, user_agent, browser, os,
					country_code, country, region_code, region, city, target, hits, nicks)
				VALUES ('site', $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, COALESCE((
					SELECT nicks FROM access_sessions WHERE kind = 'site' AND client_key = $1
					ORDER BY last_seen_at DESC LIMIT 1), '{}'))
				RETURNING id`,
				visitor, h.Returned, ip, ua, browser, os,
				l.CountryCode, l.Country, l.RegionCode, l.Region, l.City, path, hits).Scan(&id)
		}
		if err != nil || nick == "" {
			return err
		}
		// O apelido em uso vai para o fim; os mais antigos saem da lista.
		_, err = tx.Exec(ctx, `
			UPDATE access_sessions SET nicks = (array_remove(nicks, $2) || $2::text)
				[GREATEST(cardinality(array_remove(nicks, $2)) + 2 - $3::int, 1):]
			WHERE id = $1`, id, nick, maxNicks)
		return err
	})
	if err == nil {
		s.changed(models.AccessSite)
	}
	return err
}

// Sessions devolve uma página do relatório, do acesso mais recente ao mais
// antigo, e o total. page é ajustada se passar do fim.
func (s *Service) Sessions(ctx context.Context, kind models.AccessKind, onlineOnly bool, search string, page, perPage int) (list []models.AccessSession, total, actualPage int, err error) {
	since := time.Time{}
	if onlineOnly {
		since = time.Now().Add(-onlineWindow)
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	like := "%" + esc.Replace(truncate(strings.TrimSpace(search), 100)) + "%"
	const where = ` FROM access_sessions WHERE kind = $1 AND last_seen_at >= $2 AND ($3 = '%%' OR
		concat_ws(' ', host(ip), user_agent, browser, os, city, region, country, region_code, target, array_to_string(nicks, ' ')) ILIKE $3)`

	if err = s.pool.QueryRow(ctx, `SELECT COUNT(*)`+where, kind, since, like).Scan(&total); err != nil {
		return nil, 0, 1, err
	}
	page = max(1, min(page, (total+perPage-1)/perPage))
	rows, err := s.pool.Query(ctx, `
		SELECT id, ip, user_agent, browser, os, country_code, country, region_code, region, city,
		       target, hits, started_at, last_seen_at, nicks`+where+`
		ORDER BY last_seen_at DESC, id DESC LIMIT $4 OFFSET $5`,
		kind, since, like, perPage, (page-1)*perPage)
	if err != nil {
		return nil, 0, page, err
	}
	defer rows.Close()
	now := time.Now()
	for rows.Next() {
		a := models.AccessSession{Kind: kind}
		if err = rows.Scan(&a.ID, &a.IP, &a.UserAgent, &a.Browser, &a.OS, &a.CountryCode, &a.Country,
			&a.RegionCode, &a.Region, &a.City, &a.Target, &a.Hits, &a.StartedAt, &a.LastSeenAt, &a.Nicks); err != nil {
			return nil, 0, page, err
		}
		a.Online = now.Sub(a.LastSeenAt) < onlineWindow
		a.Banned = s.Banned(kind, a.IP, a.UserAgent)
		list = append(list, a)
	}
	return list, total, page, rows.Err()
}
