// Package uploads é o repositório da fila de faixas baixadas via /enviar,
// aguardando avaliação por IA (ver internal/groqeval) antes de entrar no
// catálogo (songs).
package uploads

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/models"
)

// MaxAttempts limita quantas vezes o avaliador tenta uma faixa antes de
// desistir e marcá-la como rejeitada — sem isso, uma faixa que sempre falha
// (ex.: Groq fora do ar por horas) ocuparia o único slot de avaliação por
// minuto pra sempre, entupindo a fila para todo mundo.
const MaxAttempts = 5

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

const selectFields = `id, title, artist, deezer_id, thumbnail, filename, path, duration, status, genre, genre_source, ai_reason, attempts, song_id, requested_ip, auto, created_at`

func scanUpload(row pgx.Row) (models.Upload, error) {
	var u models.Upload
	err := row.Scan(&u.ID, &u.Title, &u.Artist, &u.DeezerID, &u.Thumbnail, &u.Filename, &u.Path,
		&u.Duration, &u.Status, &u.Genre, &u.GenreSource, &u.AIReason, &u.Attempts, &u.SongID, &u.RequestedIP, &u.Auto, &u.CreatedAt)
	return u, err
}

type CreateInput struct {
	Title       string
	Artist      string
	DeezerID    string
	Thumbnail   string
	Filename    string
	Path        string
	Duration    int
	RequestedIP string
	// Auto marca envios feitos pelo download automático (internal/autodownload),
	// não por um usuário em /enviar.
	Auto bool
	// Genre é a categoria escolhida por quem enviou; vazia (ou inválida) =
	// automática, ver resolveGenre.
	Genre string
}

func (s *Store) Create(ctx context.Context, in CreateInput) (int64, error) {
	genre, source := s.resolveGenre(ctx, in.Genre, in.Artist)
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO uploads (title, artist, deezer_id, thumbnail, filename, path, duration, requested_ip, auto, genre, genre_source)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id`,
		in.Title, in.Artist, in.DeezerID, in.Thumbnail, in.Filename, in.Path, in.Duration, in.RequestedIP, in.Auto, genre, source,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("inserindo upload: %w", err)
	}
	return id, nil
}

// HasPending diz se há envio esperando avaliação — evita gastar a cota da
// Groq com a fila vazia.
func (s *Store) HasPending(ctx context.Context) (bool, error) {
	var ok bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM uploads WHERE status = 'pending')`).Scan(&ok); err != nil {
		return false, fmt.Errorf("consultando fila de uploads: %w", err)
	}
	return ok, nil
}

// Release devolve o upload à fila sem contar tentativa: a falha foi da cota
// da Groq, não da faixa.
func (s *Store) Release(ctx context.Context, id int64) error {
	if _, err := s.pool.Exec(ctx, `UPDATE uploads SET status = 'pending' WHERE id = $1 AND status = 'evaluating'`, id); err != nil {
		return fmt.Errorf("devolvendo upload à fila: %w", err)
	}
	return nil
}

// ClaimNextPending reivindica atomicamente o upload pendente mais antigo,
// movendo-o para status='evaluating'. SKIP LOCKED garante que, mesmo se
// houvesse mais de uma instância da API rodando, nenhuma delas processaria
// a mesma faixa duas vezes — mas o efeito prático mais importante é dar ao
// worker de avaliação uma forma segura de "pegar 1 e só 1"
// item por rodada.
func (s *Store) ClaimNextPending(ctx context.Context) (*models.Upload, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE uploads SET status = 'evaluating'
		WHERE id = (
			SELECT id FROM uploads WHERE status = 'pending'
			ORDER BY created_at ASC LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		RETURNING `+selectFields)
	u, err := scanUpload(row)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reivindicando upload pendente: %w", err)
	}
	return &u, nil
}

// MarkApproved grava o veredito da IA e vincula o upload à música recém
// criada no catálogo.
func (s *Store) MarkApproved(ctx context.Context, id, songID int64, genre, source, reason string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE uploads SET status = 'approved', genre = $1, genre_source = $2, ai_reason = $3, song_id = $4, evaluated_at = now()
		WHERE id = $5`, genre, source, reason, songID, id)
	if err != nil {
		return fmt.Errorf("aprovando upload: %w", err)
	}
	return nil
}

func (s *Store) MarkRejected(ctx context.Context, id int64, reason string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE uploads SET status = 'rejected', ai_reason = $1, evaluated_at = now()
		WHERE id = $2`, reason, id)
	if err != nil {
		return fmt.Errorf("rejeitando upload: %w", err)
	}
	return nil
}

// MarkRetry devolve o upload para a fila (status='pending') após uma falha
// não relacionada ao conteúdo (erro de rede, Groq fora do ar etc.),
// incrementando attempts. Ao atingir MaxAttempts, desiste e rejeita — ver
// comentário em MaxAttempts.
func (s *Store) MarkRetry(ctx context.Context, id int64, failureReason string) error {
	var attempts int
	err := s.pool.QueryRow(ctx, `
		UPDATE uploads SET attempts = attempts + 1 WHERE id = $1 RETURNING attempts`, id).Scan(&attempts)
	if err != nil {
		return fmt.Errorf("incrementando tentativas: %w", err)
	}

	if attempts >= MaxAttempts {
		return s.MarkRejected(ctx, id, "falha ao avaliar após múltiplas tentativas: "+failureReason)
	}

	_, err = s.pool.Exec(ctx, `UPDATE uploads SET status = 'pending' WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("devolvendo upload à fila: %w", err)
	}
	return nil
}

func (s *Store) ListRecent(ctx context.Context, limit int) ([]models.Upload, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+selectFields+` FROM uploads ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("listando uploads: %w", err)
	}
	defer rows.Close()

	var out []models.Upload
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) GetByID(ctx context.Context, id int64) (*models.Upload, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+selectFields+` FROM uploads WHERE id = $1`, id)
	u, err := scanUpload(row)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando upload: %w", err)
	}
	return &u, nil
}

// uploadsFilter é o WHERE comum de ListByStatus e CountByStatus: status
// vazio = todos; query filtra título/artista ignorando maiúsculas e acentos.
const uploadsFilter = `WHERE ($1 = '' OR status = $1)
	AND ($2 = '' OR unaccent(title) ILIKE unaccent('%' || $2 || '%') OR unaccent(artist) ILIKE unaccent('%' || $2 || '%'))`

// ListByStatus lista uploads por status (vazio = todos) e busca em
// título/artista (vazia = sem filtro), mais recentes primeiro — usado por
// /admin/envios.
func (s *Store) ListByStatus(ctx context.Context, status, query string, limit, offset int) ([]models.Upload, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+selectFields+` FROM uploads `+uploadsFilter+`
		ORDER BY created_at DESC LIMIT $3 OFFSET $4`, status, query, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("listando uploads: %w", err)
	}
	defer rows.Close()

	var out []models.Upload
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountByStatus conta uploads com o mesmo filtro de ListByStatus — usado
// pela paginação de /admin/envios.
func (s *Store) CountByStatus(ctx context.Context, status, query string) (int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM uploads `+uploadsFilter, status, query).Scan(&total); err != nil {
		return 0, fmt.Errorf("contando uploads: %w", err)
	}
	return total, nil
}

// UpdateMeta permite ao admin corrigir título/artista/categoria de um upload
// ainda não avaliado (ou já rejeitado) antes de aprová-lo manualmente.
// chosenGenre vazio = automática (deduzida de novo, pois o artista pode ter
// mudado). A categoria de um envio já aprovado não muda: vale a da música.
func (s *Store) UpdateMeta(ctx context.Context, id int64, title, artist, chosenGenre string) error {
	genre, source := s.resolveGenre(ctx, chosenGenre, artist)
	_, err := s.pool.Exec(ctx, `
		UPDATE uploads SET title = $1, artist = $2,
			genre = CASE WHEN status = 'approved' THEN genre ELSE $3 END,
			genre_source = CASE WHEN status = 'approved' THEN genre_source ELSE $4 END
		WHERE id = $5`, title, artist, genre, source, id)
	if err != nil {
		return fmt.Errorf("atualizando upload: %w", err)
	}
	return nil
}

// LastUserCreatedAt devolve o momento do envio mais recente feito por um
// usuário (ok=false se não houver nenhum) — base do cooldown do download automático.
func (s *Store) LastUserCreatedAt(ctx context.Context) (t time.Time, ok bool, err error) {
	var last *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT max(created_at) FROM uploads WHERE NOT auto`).Scan(&last); err != nil {
		return time.Time{}, false, fmt.Errorf("consultando último envio de usuário: %w", err)
	}
	if last == nil {
		return time.Time{}, false, nil
	}
	return *last, true, nil
}

// LastAutoCreatedAt é como LastUserCreatedAt, mas só para envios automáticos —
// base do intervalo do download automático e exibido em /admin/envios.
func (s *Store) LastAutoCreatedAt(ctx context.Context) (t time.Time, ok bool, err error) {
	var last *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT max(created_at) FROM uploads WHERE auto`).Scan(&last); err != nil {
		return time.Time{}, false, fmt.Errorf("consultando último envio automático: %w", err)
	}
	if last == nil {
		return time.Time{}, false, nil
	}
	return *last, true, nil
}

// ExistsInRadio diz se a faixa já está na rádio: algum envio com o mesmo
// id do Deezer (qualquer status — uma faixa já rejeitada não deve ser
// baixada de novo), ou uma música do catálogo / envio não rejeitado com o
// mesmo título e artista (comparação sem acento e sem caixa; o artista do
// catálogo pode conter o do Deezer, ex.: "X & Y" vs "X"). deezerID vazio
// (arquivo enviado pelo painel) compara só título e artista.
func (s *Store) ExistsInRadio(ctx context.Context, deezerID, title, artist string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM uploads WHERE $1 <> '' AND deezer_id = $1)
		    OR EXISTS (
		        SELECT 1 FROM songs
		        WHERE lower(unaccent(title)) = lower(unaccent($2))
		          AND (lower(unaccent(artist)) = lower(unaccent($3))
		               OR unaccent(artist) ILIKE '%' || unaccent($3) || '%')
		    )
		    OR EXISTS (
		        SELECT 1 FROM uploads
		        WHERE status <> 'rejected'
		          AND lower(unaccent(title)) = lower(unaccent($2))
		          AND lower(unaccent(artist)) = lower(unaccent($3))
		    )`, deezerID, title, artist).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("checando se a faixa já existe: %w", err)
	}
	return exists, nil
}
