// Package queue implementa a timeline única de reprodução por gênero
// (AutoDJ + pedidos), persistida na tabela `queue_entries`. Porta funcional
// de src/lib/queue.ts — preserva as mesmas invariantes de concorrência,
// documentadas em cada método abaixo.
package queue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/cover"
	"github.com/somdomato/somdomato/api/internal/protections"
	"github.com/somdomato/somdomato/api/internal/rotation"
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/models"
)

const QueueSize = config.QueueSize

type Store struct {
	pool        *pgxpool.Pool
	protections *protections.Store
	settings    *settings.Store
}

func NewStore(pool *pgxpool.Pool, protections *protections.Store) *Store {
	return &Store{pool: pool, protections: protections, settings: settings.NewStore(pool)}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

const queueEntrySelect = `
	SELECT qe.id, s.id, s.title, s.artist, s.path, ` + cover.FallbackSQL + `, s.genre,
	       s.allowed_in_general, qe.source, qe.request_id, qe.requested_at
	FROM queue_entries qe
	JOIN songs s ON s.id = qe.song_id
	LEFT JOIN artist_covers ac ON ac.artist_name = s.artist
`

func scanQueueEntry(row pgx.Row) (models.QueueEntry, error) {
	var e models.QueueEntry
	var source string
	err := row.Scan(&e.QueueEntryID, &e.SongID, &e.Title, &e.Artist, &e.Path,
		&e.Cover, &e.Genre, &e.AllowedInGeneral, &source, &e.RequestID, &e.RequestedAt)
	e.Source = models.QueueSource(source)
	return e, err
}

// GetQueue retorna a fila atual do gênero (scheduled + pending), na ordem em
// que vão tocar. As "pending" vêm sempre primeiro, na ordem em que foram
// servidas: o Liquidsoap já as pré-carregou e vai tocá-las antes de
// qualquer "scheduled". Ordenar só por position não basta — um pedido feito
// depois do pré-carregamento entra com posição negativa e apareceria no
// topo de "Próximas", embora a faixa pré-carregada (posição >= 0) toque
// antes dele.
func (s *Store) GetQueue(ctx context.Context, genre string) ([]models.QueueEntry, error) {
	rows, err := s.pool.Query(ctx, queueEntrySelect+`
		WHERE qe.genre = $1 AND qe.status IN ('scheduled', 'pending')
		ORDER BY (qe.status = 'pending') DESC, qe.served_at ASC NULLS LAST,
		         qe.position ASC, qe.id ASC`, genre)
	if err != nil {
		return nil, fmt.Errorf("consultando fila: %w", err)
	}
	defer rows.Close()

	var out []models.QueueEntry
	for rows.Next() {
		e, err := scanQueueEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// PopNext move a primeira linha "scheduled" do gênero para "pending"
// (servida ao Liquidsoap, aguardando confirmação via on_track).
func (s *Store) PopNext(ctx context.Context, genre string) (*models.QueueEntry, error) {
	row := s.pool.QueryRow(ctx, queueEntrySelect+`
		WHERE qe.genre = $1 AND qe.status = 'scheduled'
		ORDER BY qe.position ASC, qe.id ASC LIMIT 1`, genre)
	entry, err := scanQueueEntry(row)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando cabeça da fila: %w", err)
	}

	if _, err := s.pool.Exec(ctx, `UPDATE queue_entries SET status = 'pending', served_at = clock_timestamp() WHERE id = $1`, entry.QueueEntryID); err != nil {
		return nil, fmt.Errorf("promovendo para pending: %w", err)
	}
	return &entry, nil
}

// PlayNext coloca a música na cabeça da fila "scheduled" do gênero (antes
// até dos pedidos), com source "admin" — usado pelo "Tocar" do admin. Não
// marca nada como "current": isso só acontece quando o Liquidsoap de fato
// começa a tocá-la (on_track -> SetCurrent), para a UI nunca exibir uma
// faixa que não está no ar. Remove entradas "admin" agendadas anteriores
// do gênero, para que cliques repetidos não empilhem músicas.
func (s *Store) PlayNext(ctx context.Context, genre string, songID int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		DELETE FROM queue_entries
		WHERE genre = $1 AND status = 'scheduled' AND source = 'admin'`, genre); err != nil {
		return fmt.Errorf("limpando músicas do admin agendadas: %w", err)
	}

	var minPos int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MIN(position), 0) FROM queue_entries
		WHERE genre = $1 AND status = 'scheduled'`, genre).Scan(&minPos); err != nil {
		return fmt.Errorf("calculando posição da cabeça: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO queue_entries (genre, song_id, status, source, position)
		VALUES ($1, $2, 'scheduled', 'admin', $3)`, genre, songID, minPos-1); err != nil {
		return fmt.Errorf("inserindo música do admin na fila: %w", err)
	}
	return tx.Commit(ctx)
}

// HeadIsAdmin informa se a próxima faixa "scheduled" do gênero foi colocada
// pelo admin (PlayNext) — nesse caso /internal/music não deve intercalar
// uma vinheta antes dela.
func (s *Store) HeadIsAdmin(ctx context.Context, genre string) (bool, error) {
	var source string
	err := s.pool.QueryRow(ctx, `
		SELECT source FROM queue_entries
		WHERE genre = $1 AND status = 'scheduled'
		ORDER BY position ASC, id ASC LIMIT 1`, genre).Scan(&source)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("consultando cabeça da fila: %w", err)
	}
	return source == string(models.SourceAdmin), nil
}

// RemoveMissingSong remove uma música (e registros relacionados) quando seu
// arquivo não é mais encontrado em disco.
func (s *Store) RemoveMissingSong(ctx context.Context, songID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM songs WHERE id = $1`, songID)
	// requests/queue_entries têm ON DELETE CASCADE — ver migration 0001.
	if err != nil {
		return fmt.Errorf("removendo música ausente: %w", err)
	}
	return s.SyncRequestsInQueue(ctx, "geral")
}

func (s *Store) getLastServedSongID(ctx context.Context, genre string) (*int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		SELECT song_id FROM queue_entries
		WHERE genre = $1 AND status IN ('pending', 'current', 'played')
		ORDER BY id DESC LIMIT 1`, genre).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// EnsureQueue garante QueueSize itens "scheduled" no gênero, completando com
// sorteios do AutoDJ. Não faz nada se a fila já tiver QueueSize ou mais.
//
// NÃO chama SyncRequestsInQueue aqui: EnsureQueue é invocada a cada poll do
// Liquidsoap — rebuildar o bloco de pedidos nessa frequência criaria uma
// janela onde leitores concorrentes veem a fila de pedidos vazia ou
// duplicada no meio do delete+insert. A sincronização já acontece nos
// pontos de mutação de `requests`.
func (s *Store) EnsureQueue(ctx context.Context, genre string) error {
	if err := s.purgeForeignScheduled(ctx, genre); err != nil {
		return err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, song_id FROM queue_entries WHERE genre = $1 AND status = 'scheduled'`, genre)
	if err != nil {
		return fmt.Errorf("consultando scheduled: %w", err)
	}
	type sched struct {
		id, songID int64
	}
	var scheduled []sched
	for rows.Next() {
		var e sched
		if err := rows.Scan(&e.id, &e.songID); err != nil {
			rows.Close()
			return err
		}
		scheduled = append(scheduled, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	if len(scheduled) >= QueueSize {
		return nil
	}

	excludeIDs := make(map[int64]bool, len(scheduled))
	for _, e := range scheduled {
		excludeIDs[e.songID] = true
	}
	lastServed, err := s.getLastServedSongID(ctx, genre)
	if err != nil {
		return err
	}
	if lastServed != nil {
		excludeIDs[*lastServed] = true
	}

	needed := QueueSize - len(scheduled)
	pool, err := s.pickAutoDJCandidates(ctx, genre, excludeIDs, needed)
	if err != nil {
		return err
	}

	var maxPos int
	err = s.pool.QueryRow(ctx, `
		SELECT COALESCE(MAX(position), -1) FROM queue_entries
		WHERE genre = $1 AND status = 'scheduled' AND source = 'autodj'`, genre).Scan(&maxPos)
	if err != nil {
		return fmt.Errorf("calculando próxima posição: %w", err)
	}
	nextPosition := maxPos + 1

	added := 0
	for added < needed && len(pool) > 0 {
		var song *models.Song
		song, pool = rotation.WeightedPickAndRemove(pool)
		if song == nil {
			continue
		}

		if !fileExists(song.Path) {
			if err := s.RemoveMissingSong(ctx, song.ID); err != nil {
				return err
			}
			continue
		}

		if _, err := s.pool.Exec(ctx, `
			INSERT INTO queue_entries (genre, song_id, status, source, position)
			VALUES ($1, $2, 'scheduled', 'autodj', $3)`, genre, song.ID, nextPosition); err != nil {
			return fmt.Errorf("inserindo na fila: %w", err)
		}
		nextPosition++
		added++

		// Evita que outra música do mesmo artista seja sorteada logo em
		// seguida dentro deste mesmo preenchimento.
		pool = rotation.RemoveSameArtist(pool, song.Artist)
	}

	return nil
}

// SyncRequestsInQueue reconstrói o bloco de pedidos "scheduled" do gênero
// "geral" a partir da tabela `requests`, preservando os itens AutoDJ já
// presentes (exceto duplicatas — pedido tem prioridade). Deve ser chamada
// após qualquer inserção/remoção/reordenação em `requests`.
//
// Tudo roda numa única transação: sem isso, leitores concorrentes
// (GetQueue/PopNext) podiam ver a fila de pedidos momentaneamente vazia
// entre o DELETE e os INSERTs, ou duplicada se duas chamadas se
// entrelaçassem.
func (s *Store) SyncRequestsInQueue(ctx context.Context, genre string) error {
	if genre != "geral" {
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		DELETE FROM queue_entries
		WHERE genre = $1 AND status = 'scheduled' AND source = 'request'`, genre); err != nil {
		return fmt.Errorf("limpando bloco de pedidos: %w", err)
	}

	rows, err := tx.Query(ctx, `
		SELECT r.id, s.id, r.created_at, r.requested_by FROM requests r
		JOIN songs s ON s.id = r.song_id
		ORDER BY r."order" ASC, r.created_at ASC`)
	if err != nil {
		return fmt.Errorf("consultando pedidos pendentes: %w", err)
	}
	type pending struct {
		requestID, songID int64
		requestedAt       time.Time
		requestedBy       string
	}
	var list []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.requestID, &p.songID, &p.requestedAt, &p.requestedBy); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	if len(list) == 0 {
		return tx.Commit(ctx)
	}

	total := len(list)
	songIDs := make([]int64, total)
	for i, p := range list {
		// Pedidos sempre ocupam posições negativas — antes de qualquer
		// linha "scheduled" do AutoDJ (posições >= 0).
		position := -(total - i)
		if _, err := tx.Exec(ctx, `
			INSERT INTO queue_entries (genre, song_id, status, source, request_id, requested_at, requested_by, position)
			VALUES ($1, $2, 'scheduled', 'request', $3, $4, $5, $6)`,
			genre, p.songID, p.requestID, p.requestedAt, p.requestedBy, position); err != nil {
			return fmt.Errorf("inserindo pedido na fila: %w", err)
		}
		songIDs[i] = p.songID
	}

	// Pedido tem prioridade sobre AutoDJ: remove duplicatas AutoDJ
	// "scheduled" da mesma música.
	if _, err := tx.Exec(ctx, `
		DELETE FROM queue_entries
		WHERE genre = $1 AND status = 'scheduled' AND source = 'autodj' AND song_id = ANY($2)`,
		genre, songIDs); err != nil {
		return fmt.Errorf("removendo duplicatas autodj: %w", err)
	}

	return tx.Commit(ctx)
}

// SetCurrent confirma o início de reprodução (on_track do Liquidsoap, ou
// injeção manual via admin): promove a linha "pending" correspondente para
// "current" — ou cria uma linha "current" nova se não havia pending (ex.:
// admin forçando tocar fora da fila). Sempre rebaixa qualquer "current"
// anterior do gênero para "played" antes de promover a nova, respeitando o
// índice único parcial (genre) WHERE status='current'.
type SetCurrentParams struct {
	Genre                string
	SongID               int64
	Source               models.QueueSource // "" -> "admin"
	WasRequestedFallback bool
}

// ErrStaleConfirmation indica que SetCurrent recebeu uma confirmação que
// não deve mudar a "current": duplicada (a música já é a current — ex.:
// retry do curl cuja primeira tentativa chegou) ou atrasada (a música foi
// servida antes da current e já descartada como "skipped"). Os on_track do
// Liquidsoap rodam em threads separadas (thread.run), então num skip logo
// após o início de uma faixa as duas notificações podem chegar invertidas;
// sem esta checagem a mais antiga criava uma "current" avulsa e o player
// ficava mostrando uma música que já não estava no ar.
var ErrStaleConfirmation = errors.New("confirmação de início duplicada ou fora de ordem")

// isStaleConfirmation decide, quando não há "pending" da música, se a
// confirmação é duplicada/atrasada (ver ErrStaleConfirmation).
func isStaleConfirmation(ctx context.Context, tx pgx.Tx, genre string, songID int64) (bool, error) {
	var curSongID int64
	var curServedAt *time.Time
	err := tx.QueryRow(ctx, `
		SELECT song_id, served_at FROM queue_entries
		WHERE genre = $1 AND status = 'current' LIMIT 1`, genre).Scan(&curSongID, &curServedAt)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("consultando current: %w", err)
	}
	if curSongID == songID {
		return true, nil
	}
	if curServedAt == nil {
		return false, nil
	}

	// Última vez que esta música foi servida ao Liquidsoap nesse gênero: se
	// foi descartada e servida antes da current, a notificação é antiga.
	var status string
	var servedAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT status, served_at FROM queue_entries
		WHERE genre = $1 AND song_id = $2 AND served_at IS NOT NULL
		ORDER BY served_at DESC LIMIT 1`, genre, songID).Scan(&status, &servedAt)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("consultando última entrega da música: %w", err)
	}
	return status == "skipped" && servedAt.Before(*curServedAt), nil
}

func (s *Store) SetCurrent(ctx context.Context, p SetCurrentParams) (*models.ConfirmedCurrent, error) {
	var song models.Song
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.title, s.artist, s.path, `+cover.FallbackSQL+`, s.genre, s.allowed_in_general
		FROM songs s
		LEFT JOIN artist_covers ac ON ac.artist_name = s.artist
		WHERE s.id = $1`, p.SongID).
		Scan(&song.ID, &song.Title, &song.Artist, &song.Path, &song.Cover, &song.Genre, &song.AllowedInGeneral)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando música: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var pendingID int64
	var pendingSource string
	var pendingRequestedAt, pendingServedAt *time.Time
	hasPending := true
	err = tx.QueryRow(ctx, `
		SELECT id, source, requested_at, served_at FROM queue_entries
		WHERE genre = $1 AND status = 'pending' AND song_id = $2
		ORDER BY id DESC LIMIT 1`, p.Genre, p.SongID).Scan(&pendingID, &pendingSource, &pendingRequestedAt, &pendingServedAt)
	if err == pgx.ErrNoRows {
		hasPending = false
	} else if err != nil {
		return nil, fmt.Errorf("buscando pending correspondente: %w", err)
	}

	if !hasPending {
		stale, err := isStaleConfirmation(ctx, tx, p.Genre, p.SongID)
		if err != nil {
			return nil, err
		}
		if stale {
			return nil, ErrStaleConfirmation
		}
	}

	// Rebaixa a "current" anterior ANTES de promover a nova.
	if _, err := tx.Exec(ctx, `
		UPDATE queue_entries SET status = 'played', ended_at = now()
		WHERE genre = $1 AND status = 'current'`, p.Genre); err != nil {
		return nil, fmt.Errorf("rebaixando current anterior: %w", err)
	}

	wasRequested := p.WasRequestedFallback
	var requestedAt *time.Time

	if hasPending {
		if _, err := tx.Exec(ctx, `
			UPDATE queue_entries SET status = 'current', started_at = now() WHERE id = $1`, pendingID); err != nil {
			return nil, fmt.Errorf("promovendo pending para current: %w", err)
		}
		// Toda pending servida antes desta nunca vai tocar (o Liquidsoap
		// toca na ordem em que pede) — ex.: sobrou de um restart.
		if pendingServedAt != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE queue_entries SET status = 'skipped', ended_at = now()
				WHERE genre = $1 AND status = 'pending'
				  AND (served_at IS NULL OR served_at < $2)`, p.Genre, *pendingServedAt); err != nil {
				return nil, fmt.Errorf("descartando pending anteriores: %w", err)
			}
		}
		wasRequested = pendingSource == string(models.SourceRequest)
		requestedAt = pendingRequestedAt
	} else {
		source := p.Source
		if source == "" {
			source = models.SourceAdmin
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO queue_entries (genre, song_id, status, source, started_at)
			VALUES ($1, $2, 'current', $3, now())`, p.Genre, p.SongID, source); err != nil {
			return nil, fmt.Errorf("inserindo current avulsa: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &models.ConfirmedCurrent{
		SongID: song.ID, Title: song.Title, Artist: song.Artist, Path: song.Path,
		// Genre é o da transmissão (p.Genre), não o cadastrado na música —
		// uma faixa allowed_in_general tocada no "geral" mantém seu próprio
		// genre na tabela songs, mas o evento precisa refletir em qual rádio
		// ela está de fato tocando.
		Cover: song.Cover, Genre: p.Genre, AllowedInGeneral: song.AllowedInGeneral,
		WasRequested: wasRequested, RequestedAt: requestedAt,
	}, nil
}

// FlushStalePending marca como "skipped" (nunca confirmadas) as linhas
// "pending" órfãs do gênero, ao servir exceptQueueEntryID ao Liquidsoap.
// Preserva a pending servida mais recentemente antes dela: o Liquidsoap pede
// a próxima faixa no mesmo instante em que a anterior começa a tocar, então
// essa ainda pode estar com o on_track a caminho. Ela só é descartada aqui
// na entrega seguinte (ou pelo SetCurrent de uma faixa servida depois dela).
// Retorna quantas linhas foram descartadas.
func (s *Store) FlushStalePending(ctx context.Context, genre string, exceptQueueEntryID int64) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE queue_entries SET status = 'skipped', ended_at = now()
		WHERE genre = $1 AND status = 'pending' AND id <> $2
		  AND id <> (
		    SELECT id FROM queue_entries
		    WHERE genre = $1 AND status = 'pending' AND id <> $2
		    ORDER BY served_at DESC NULLS LAST, id DESC LIMIT 1
		  )`, genre, exceptQueueEntryID)
	if err != nil {
		return 0, fmt.Errorf("descartando pending órfãs: %w", err)
	}
	return tag.RowsAffected(), nil
}

func (s *Store) fetchGenrePool(ctx context.Context, genre string, ignoreTimeSlot bool) ([]models.Song, error) {
	query := `
		SELECT id, title, artist, album, path, cover, time_slots, rotation, genre, allowed_in_general, requests_count, likes_count, dislikes_count, created_at
		FROM songs WHERE `
	var args []any

	if genre == "geral" {
		query += `(genre = 'geral' OR allowed_in_general = true)`
	} else {
		query += `genre = $1`
		args = append(args, genre)
	}

	if !ignoreTimeSlot {
		now := time.Now()
		slot := currentTimeSlotBit(now)
		query += fmt.Sprintf(` AND (time_slots & $%d) > 0`, len(args)+1)
		args = append(args, slot)
	}

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("consultando pool do gênero: %w", err)
	}
	defer rows.Close()

	var out []models.Song
	for rows.Next() {
		var song models.Song
		if err := rows.Scan(&song.ID, &song.Title, &song.Artist, &song.Album, &song.Path,
			&song.Cover, &song.TimeSlots, &song.Rotation, &song.Genre, &song.AllowedInGeneral,
			&song.RequestsCount, &song.LikesCount, &song.DislikesCount, &song.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, song)
	}
	return out, rows.Err()
}

// genreHasSongs indica se existe alguma música cadastrada no gênero (ou,
// para "geral", também as marcadas allowed_in_general), ignorando horário,
// proteções e exclusões — é a checagem de catálogo, não de disponibilidade
// momentânea.
func (s *Store) genreHasSongs(ctx context.Context, genre string) (bool, error) {
	var query string
	var args []any
	if genre == "geral" {
		query = `SELECT EXISTS(SELECT 1 FROM songs WHERE genre = 'geral' OR allowed_in_general = true)`
	} else {
		query = `SELECT EXISTS(SELECT 1 FROM songs WHERE genre = $1)`
		args = append(args, genre)
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, query, args...).Scan(&exists); err != nil {
		return false, fmt.Errorf("checando catálogo do gênero: %w", err)
	}
	return exists, nil
}

// fetchAllSongsPool busca músicas de qualquer gênero, usado apenas quando o
// gênero alvo não tem nenhuma música própria cadastrada.
func (s *Store) fetchAllSongsPool(ctx context.Context, ignoreTimeSlot bool) ([]models.Song, error) {
	query := `
		SELECT id, title, artist, album, path, cover, time_slots, rotation, genre, allowed_in_general, requests_count, likes_count, dislikes_count, created_at
		FROM songs`
	var args []any

	if !ignoreTimeSlot {
		now := time.Now()
		slot := currentTimeSlotBit(now)
		query += ` WHERE (time_slots & $1) > 0`
		args = append(args, slot)
	}

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("consultando pool geral (todos os gêneros): %w", err)
	}
	defer rows.Close()

	var out []models.Song
	for rows.Next() {
		var song models.Song
		if err := rows.Scan(&song.ID, &song.Title, &song.Artist, &song.Album, &song.Path,
			&song.Cover, &song.TimeSlots, &song.Rotation, &song.Genre, &song.AllowedInGeneral,
			&song.RequestsCount, &song.LikesCount, &song.DislikesCount, &song.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, song)
	}
	return out, rows.Err()
}

func currentTimeSlotBit(now time.Time) int {
	hour := now.Hour()
	switch {
	case hour >= 0 && hour < 6:
		return int(config.SlotMadrugada)
	case hour >= 6 && hour < 12:
		return int(config.SlotManha)
	case hour >= 12 && hour < 18:
		return int(config.SlotTarde)
	default:
		return int(config.SlotNoite)
	}
}

func applyProtections(songs []models.Song, blocked protections.Blocked, excludeIDs map[int64]bool) []models.Song {
	blockedSongSet := make(map[int64]bool, len(blocked.SongIDs))
	for _, id := range blocked.SongIDs {
		blockedSongSet[id] = true
	}
	blockedArtistSet := make(map[string]bool, len(blocked.Artists))
	for _, a := range blocked.Artists {
		blockedArtistSet[a] = true
	}

	var out []models.Song
	for _, song := range songs {
		if excludeIDs[song.ID] || blockedSongSet[song.ID] || blockedArtistSet[song.Artist] {
			continue
		}
		out = append(out, song)
	}
	return out
}

// GenreExclusivity descreve, para uma rádio temática, quanto do catálogo
// total é dela e se isso já basta para ela tocar só o próprio gênero.
type GenreExclusivity struct {
	Genre     string
	Count     int
	Total     int
	Pct       float64 // Count/Total*100
	Threshold float64 // percentual configurado (settings.KeyGenreExclusivePct)
	Exclusive bool
}

// isExclusive: a rádio tem música própria e atingiu o percentual mínimo do
// catálogo inteiro.
func isExclusive(count, total int, thresholdPct float64) bool {
	if count == 0 || total == 0 {
		return false
	}
	return float64(count)*100 >= thresholdPct*float64(total)
}

// GenreExclusivities calcula o status de todas as rádios temáticas (todas
// menos "geral", que por definição mistura gêneros).
func (s *Store) GenreExclusivities(ctx context.Context) ([]GenreExclusivity, error) {
	threshold, err := s.settings.GetGenreExclusivePct(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT genre, COUNT(*) FROM songs GROUP BY genre`)
	if err != nil {
		return nil, fmt.Errorf("contando músicas por gênero: %w", err)
	}
	defer rows.Close()
	counts := map[string]int{}
	total := 0
	for rows.Next() {
		var g string
		var n int
		if err := rows.Scan(&g, &n); err != nil {
			return nil, err
		}
		counts[g] = n
		total += n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []GenreExclusivity
	for _, g := range config.AllGenres {
		if g == config.GenreGeral {
			continue
		}
		e := GenreExclusivity{Genre: string(g), Count: counts[string(g)], Total: total, Threshold: threshold}
		if total > 0 {
			e.Pct = float64(e.Count) * 100 / float64(total)
		}
		e.Exclusive = isExclusive(e.Count, total, threshold)
		out = append(out, e)
	}
	return out, nil
}

// genreIsExclusive informa se a rádio temática já atingiu o percentual
// configurado do catálogo — a partir daí ela nunca mais toca outros gêneros.
func (s *Store) genreIsExclusive(ctx context.Context, genre string) (bool, error) {
	if genre == string(config.GenreGeral) {
		return false, nil
	}
	threshold, err := s.settings.GetGenreExclusivePct(ctx)
	if err != nil {
		return false, err
	}
	var count, total int
	if err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE genre = $1), COUNT(*) FROM songs`, genre).Scan(&count, &total); err != nil {
		return false, fmt.Errorf("contando catálogo do gênero: %w", err)
	}
	return isExclusive(count, total, threshold), nil
}

// purgeForeignScheduled remove da fila "scheduled" de uma rádio temática
// exclusiva as faixas AutoDJ de outros gêneros. Elas entram quando a rádio
// ainda estava abaixo do percentual (fallback para o catálogo inteiro) ou
// quando a música foi reclassificada depois de agendada; sem essa limpeza
// continuariam tocando mesmo depois de a rádio atingir o mínimo. Entradas
// do admin ("Tocar") são escolha explícita e ficam.
func (s *Store) purgeForeignScheduled(ctx context.Context, genre string) error {
	if genre == string(config.GenreGeral) {
		return nil
	}
	var foreign bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
		  SELECT 1 FROM queue_entries qe JOIN songs s ON s.id = qe.song_id
		  WHERE qe.genre = $1 AND qe.status = 'scheduled' AND qe.source = 'autodj'
		    AND s.genre <> $1)`, genre).Scan(&foreign); err != nil {
		return fmt.Errorf("checando faixas de outros gêneros na fila: %w", err)
	}
	if !foreign {
		return nil
	}
	exclusive, err := s.genreIsExclusive(ctx, genre)
	if err != nil || !exclusive {
		return err
	}
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM queue_entries qe USING songs s
		WHERE s.id = qe.song_id AND qe.genre = $1 AND qe.status = 'scheduled'
		  AND qe.source = 'autodj' AND s.genre <> $1`, genre); err != nil {
		return fmt.Errorf("removendo faixas de outros gêneros da fila: %w", err)
	}
	return nil
}

// pickAutoDJCandidates busca o pool de músicas disponíveis para o gênero. Um
// estilo com música própria cadastrada toca APENAS as músicas atribuídas a
// ele (a única ampliação possível é o filtro de horário, quando o catálogo
// do próprio gênero no slot atual é insuficiente) — nunca é completado com
// músicas de outros gêneros só para bater a quantidade da fila.
//
// Quando, com as proteções de repetição aplicadas, não sobra nenhuma
// candidata (catálogo próprio pequeno), o comportamento depende do tamanho
// do catálogo do gênero:
//   - abaixo do percentual configurado (settings.KeyGenreExclusivePct, 2%
//     por padrão) do total de músicas, cai para o catálogo inteiro (qualquer
//     gênero), ainda respeitando as proteções;
//   - a partir desse percentual a rádio é exclusiva: nunca toca outro
//     gênero. Em vez disso afrouxa as proteções DENTRO do gênero (primeiro
//     libera artistas recentes, depois músicas do histórico recente), para a
//     rádio nunca ficar muda.
func (s *Store) pickAutoDJCandidates(ctx context.Context, genre string, excludeIDs map[int64]bool, needed int) ([]models.Song, error) {
	blocked, err := s.protections.GetBlockedSongIDs(ctx, genre)
	if err != nil {
		return nil, err
	}

	hasSongs, err := s.genreHasSongs(ctx, genre)
	if err != nil {
		return nil, err
	}

	if !hasSongs {
		anySlot, err := s.fetchAllSongsPool(ctx, true)
		if err != nil {
			return nil, err
		}
		return applyProtections(anySlot, blocked, excludeIDs), nil
	}

	inSlot, err := s.fetchGenrePool(ctx, genre, false)
	if err != nil {
		return nil, err
	}
	pool := applyProtections(inSlot, blocked, excludeIDs)
	if len(pool) >= needed {
		return pool, nil
	}

	anySlot, err := s.fetchGenrePool(ctx, genre, true)
	if err != nil {
		return nil, err
	}
	relaxed := applyProtections(anySlot, blocked, excludeIDs)
	if len(relaxed) > len(pool) {
		pool = relaxed
	}
	if len(pool) > 0 {
		return pool, nil
	}

	exclusive, err := s.genreIsExclusive(ctx, genre)
	if err != nil {
		return nil, err
	}
	if exclusive {
		// Libera artistas recentes, mantendo músicas recentes bloqueadas.
		if p := applyProtections(anySlot, protections.Blocked{SongIDs: blocked.SongIDs}, excludeIDs); len(p) > 0 {
			return p, nil
		}
		// Libera também o histórico recente: só a fila atual e a última
		// servida continuam de fora.
		if p := applyProtections(anySlot, protections.Blocked{}, excludeIDs); len(p) > 0 {
			return p, nil
		}
		// Todas as músicas do gênero já estão na fila: deixa a fila mais
		// curta em vez de repetir faixas nela. Só com a fila vazia (gênero
		// de uma única música, que acabou de tocar) repete — melhor que
		// tocar outro gênero ou deixar a rádio muda.
		if needed >= QueueSize {
			return anySlot, nil
		}
		return nil, nil
	}

	// Catálogo próprio pequeno demais (abaixo do percentual): com poucas
	// músicas/artistas, as proteções (últimas 20 tocadas, 10 artistas
	// recentes) esgotam o gênero e a rádio ficaria muda. Só nesse caso —
	// pool totalmente vazio — usa o catálogo inteiro, ainda respeitando as
	// proteções.
	all, err := s.fetchAllSongsPool(ctx, true)
	if err != nil {
		return nil, err
	}
	return applyProtections(all, blocked, excludeIDs), nil
}
