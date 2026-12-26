// Package requests gerencia pedidos de ouvintes (tabela `requests`) e
// mantém a fila (`queue_entries`) sincronizada após cada mutação — porta de
// src/actions/requests.ts.
package requests

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/internal/cover"
	"github.com/somdomato/somdomato/api/internal/protections"
	"github.com/somdomato/somdomato/api/internal/queue"
	"github.com/somdomato/somdomato/api/models"
)

type Store struct {
	pool        *pgxpool.Pool
	protections *protections.Store
	queue       *queue.Store
}

func NewStore(pool *pgxpool.Pool, protections *protections.Store, queue *queue.Store) *Store {
	return &Store{pool: pool, protections: protections, queue: queue}
}

var ErrRepeated = fmt.Errorf("música bloqueada por proteção anti-repetição")

// Add valida a proteção anti-repetição, insere o pedido e ressincroniza a
// fila do "geral" (única stream que aceita pedidos). skipRepetitionCheck
// permite que admins e super admins logados ignorem as restrições de
// artista/música repetidos. requestedBy é a conta do chat de quem pediu, ou
// "" para visitantes; é público (sai em /api/now-playing).
func (s *Store) Add(ctx context.Context, songID int64, requestedBy string, skipRepetitionCheck bool) (protections.RepetitionResult, error) {
	var title, artist string
	if err := s.pool.QueryRow(ctx, `SELECT title, artist FROM songs WHERE id = $1`, songID).Scan(&title, &artist); err != nil {
		return protections.RepetitionResult{}, fmt.Errorf("buscando música do pedido: %w", err)
	}

	if !skipRepetitionCheck {
		result, err := s.protections.CheckRepetition(ctx, songID, title, artist)
		if err != nil {
			return protections.RepetitionResult{}, err
		}
		if result.Repeated {
			return result, nil
		}
	}

	var maxOrder int
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(MAX("order"), -1) FROM requests`).Scan(&maxOrder); err != nil {
		return protections.RepetitionResult{}, fmt.Errorf("calculando ordem do pedido: %w", err)
	}

	if _, err := s.pool.Exec(ctx, `
		INSERT INTO requests (song_id, genre, "order", requested_by) VALUES ($1, 'geral', $2, $3)`, songID, maxOrder+1, requestedBy); err != nil {
		return protections.RepetitionResult{}, fmt.Errorf("inserindo pedido: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE songs SET requests_count = requests_count + 1 WHERE id = $1`, songID); err != nil {
		return protections.RepetitionResult{}, fmt.Errorf("incrementando contador de pedidos: %w", err)
	}

	if err := s.queue.SyncRequestsInQueue(ctx, "geral"); err != nil {
		return protections.RepetitionResult{}, err
	}
	return protections.RepetitionResult{}, nil
}

func (s *Store) Remove(ctx context.Context, requestID int64) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM requests WHERE id = $1`, requestID); err != nil {
		return fmt.Errorf("removendo pedido: %w", err)
	}
	return s.queue.SyncRequestsInQueue(ctx, "geral")
}

type PendingRequest struct {
	RequestID int64
	// Position é a posição do pedido na fila completa (1 = próximo), mesmo
	// quando a lista vem filtrada por SearchPending.
	Position int
	Song     models.Song
}

func (s *Store) ListPending(ctx context.Context) ([]PendingRequest, error) {
	return s.SearchPending(ctx, "")
}

// SearchPending lista os pedidos pendentes cuja música tem `query` no
// título ou no artista, ignorando maiúsculas e acentos ("voce" encontra
// "Você"); query vazia devolve a fila inteira.
func (s *Store) SearchPending(ctx context.Context, query string) ([]PendingRequest, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, position, song_id, title, artist, cover, path FROM (
			SELECT r.id, row_number() OVER (ORDER BY r."order" ASC, r.created_at ASC) AS position,
			       s.id AS song_id, s.title, s.artist, `+cover.FallbackSQL+` AS cover, s.path
			FROM requests r
			JOIN songs s ON s.id = r.song_id
			LEFT JOIN artist_covers ac ON ac.artist_name = s.artist
		) q
		WHERE $1 = '' OR unaccent(title) ILIKE unaccent('%' || $1 || '%') OR unaccent(artist) ILIKE unaccent('%' || $1 || '%')
		ORDER BY position`, query)
	if err != nil {
		return nil, fmt.Errorf("listando pedidos pendentes: %w", err)
	}
	defer rows.Close()

	var out []PendingRequest
	for rows.Next() {
		var p PendingRequest
		if err := rows.Scan(&p.RequestID, &p.Position, &p.Song.ID, &p.Song.Title, &p.Song.Artist, &p.Song.Cover, &p.Song.Path); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ServedRequest é um pedido já entregue ao Liquidsoap. A linha em `requests`
// é apagada nessa entrega (ver handleGetMusic), então o registro vem de
// `queue_entries`.
type ServedRequest struct {
	Title       string
	Artist      string
	Cover       string
	RequestedBy string // "" = visitante
	RequestedAt *time.Time
	Status      string // pending | current | played | skipped
}

// SearchServed lista os últimos pedidos já entregues ao Liquidsoap, do mais
// recente para o mais antigo, com o mesmo filtro de SearchPending.
func (s *Store) SearchServed(ctx context.Context, query string, limit int) ([]ServedRequest, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.title, s.artist, `+cover.FallbackSQL+`, qe.requested_by, qe.requested_at, qe.status
		FROM queue_entries qe
		JOIN songs s ON s.id = qe.song_id
		LEFT JOIN artist_covers ac ON ac.artist_name = s.artist
		WHERE qe.source = 'request' AND qe.status <> 'scheduled'
		  AND ($1 = '' OR unaccent(s.title) ILIKE unaccent('%' || $1 || '%') OR unaccent(s.artist) ILIKE unaccent('%' || $1 || '%'))
		ORDER BY qe.served_at DESC NULLS LAST, qe.id DESC
		LIMIT $2`, query, limit)
	if err != nil {
		return nil, fmt.Errorf("listando pedidos atendidos: %w", err)
	}
	defer rows.Close()

	var out []ServedRequest
	for rows.Next() {
		var r ServedRequest
		if err := rows.Scan(&r.Title, &r.Artist, &r.Cover, &r.RequestedBy, &r.RequestedAt, &r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
