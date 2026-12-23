package access

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/models"
)

const (
	streamPollInterval = 15 * time.Second
	// ipTag é o marcador que o Nginx acrescenta ao User-Agent repassado ao
	// Icecast (ver 02-radio.somdomato.com.conf.j2): o Icecast 2.4 ignora
	// X-Real-IP e veria todo mundo como 127.0.0.1.
	ipTag = "sdm-ip="
)

type listener struct {
	Genre     string
	ID        string
	IP        netip.Addr
	UserAgent string
	Connected time.Duration
}

type listClients struct {
	Listeners []struct {
		IP        string `xml:"IP"`
		UserAgent string `xml:"UserAgent"`
		Connected int64  `xml:"Connected"`
		ID        string `xml:"ID"`
	} `xml:"source>listener"`
}

// parseListeners lê a resposta de /admin/listclients. Conexões do próprio
// servidor (sem o marcador do Nginx) não são ouvintes e ficam de fora.
func parseListeners(r io.Reader, genre string) ([]listener, error) {
	var doc listClients
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, err
	}
	var out []listener
	for _, c := range doc.Listeners {
		ip, err := netip.ParseAddr(strings.TrimSpace(c.IP))
		if err != nil {
			continue
		}
		ip = ip.Unmap().WithZone("")
		ua := c.UserAgent
		// Só vale o marcador posto pelo proxy local, e só o último: em conexão
		// direta à porta 8000 o cliente poderia forjá-lo.
		if ip.IsLoopback() {
			i := strings.LastIndex(ua, ipTag)
			if i < 0 {
				continue
			}
			real, err := netip.ParseAddr(strings.TrimSpace(ua[i+len(ipTag):]))
			if err != nil {
				continue
			}
			ip, ua = real.Unmap(), strings.TrimSpace(ua[:i])
		}
		out = append(out, listener{
			Genre: genre, ID: c.ID, IP: ip, UserAgent: truncate(ua, maxUserAgent),
			Connected: time.Duration(c.Connected) * time.Second,
		})
	}
	return out, nil
}

// PollNow antecipa a próxima leitura do Icecast (não bloqueia).
func (s *Service) PollNow() {
	select {
	case s.poll <- struct{}{}:
	default:
	}
}

func (s *Service) runStream(ctx context.Context) {
	if s.icecastPassword == "" {
		s.log.Warn("ICECAST_ADMIN_PASSWORD não configurado — ouvintes da stream não serão listados")
		return
	}
	t := time.NewTicker(streamPollInterval)
	defer t.Stop()
	failing := false
	for {
		err := s.pollStream(ctx)
		// Uma linha por queda, não uma a cada 15s.
		if err != nil && !failing && ctx.Err() == nil {
			s.log.Error("lendo ouvintes do Icecast", "error", err)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.poll:
		}
	}
}

func (s *Service) admin(ctx context.Context, command string, q url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.icecastURL+"/admin/"+command+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("admin", s.icecastPassword)
	return http.DefaultClient.Do(req)
}

func (s *Service) pollStream(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var firstErr error
	var seen []listener
	for _, g := range config.AllGenres {
		list, err := s.fetchListeners(ctx, string(g))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, l := range list {
			// Também grava quem está sendo derrubado: a tentativa interessa.
			seen = append(seen, l)
			if s.Banned(models.AccessStream, l.IP, l.UserAgent) {
				if err := s.kick(ctx, l); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	if err := s.recordStream(ctx, seen); err != nil {
		return err
	}
	return firstErr
}

func (s *Service) fetchListeners(ctx context.Context, genre string) ([]listener, error) {
	resp, err := s.admin(ctx, "listclients", url.Values{"mount": {"/" + genre}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return parseListeners(resp.Body, genre)
	case http.StatusBadRequest, http.StatusNotFound:
		return nil, nil // rádio fora do ar: o mount não existe
	}
	return nil, fmt.Errorf("listclients %s: %s", genre, resp.Status)
}

func (s *Service) kick(ctx context.Context, l listener) error {
	resp, err := s.admin(ctx, "killclient", url.Values{"mount": {"/" + l.Genre}, "id": {l.ID}})
	if err != nil {
		return err
	}
	resp.Body.Close()
	// 400/404: já saiu por conta própria.
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("killclient: %s", resp.Status)
	}
	return nil
}

func (s *Service) recordStream(ctx context.Context, list []listener) error {
	if len(list) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	now := time.Now()
	for _, l := range list {
		browser, os := ParseUserAgent(l.UserAgent)
		loc := s.Geo.Lookup(l.IP)
		// O id do Icecast recomeça quando ele reinicia; a hora da conexão
		// (com folga para o arredondamento) distingue as sessões, inclusive
		// se a API ficou fora do ar no meio da escuta.
		batch.Queue(`
			WITH up AS (
				UPDATE access_sessions SET last_seen_at = $2
				WHERE id = (
					SELECT id FROM access_sessions
					WHERE kind = 'stream' AND ip = $4 AND client_key = $1
					  AND started_at BETWEEN $3::timestamptz - interval '10 seconds' AND $3::timestamptz + interval '10 seconds'
					LIMIT 1)
				RETURNING id
			)
			INSERT INTO access_sessions (kind, client_key, last_seen_at, started_at, ip, user_agent, browser, os,
				country_code, country, region_code, region, city, target, hits)
			SELECT 'stream', $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 1
			WHERE NOT EXISTS (SELECT 1 FROM up)`,
			l.Genre+"#"+l.ID, now, now.Add(-l.Connected), l.IP, l.UserAgent, browser, os,
			loc.CountryCode, loc.Country, loc.RegionCode, loc.Region, loc.City, l.Genre)
	}
	if err := s.pool.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	s.changed(models.AccessStream)
	return nil
}
