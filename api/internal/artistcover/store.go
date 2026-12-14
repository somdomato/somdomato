// Package artistcover resolve, cacheia (webp) e serve capas de artistas —
// buscadas em fontes externas quando faltar, ou definidas manualmente pelo
// admin. Ver comentário de pacote em resolve.go para o fluxo completo.
package artistcover

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Row é o estado conhecido da capa de um artista.
type Row struct {
	ArtistName    string
	CoverPath     *string
	Source        *string
	IsManual      bool
	Attempts      int
	LastAttemptAt *time.Time
}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) Get(ctx context.Context, artistName string) (*Row, error) {
	var r Row
	err := s.pool.QueryRow(ctx, `
		SELECT artist_name, cover_path, source, is_manual, attempts, last_attempt_at
		FROM artist_covers WHERE artist_name = $1`, artistName).
		Scan(&r.ArtistName, &r.CoverPath, &r.Source, &r.IsManual, &r.Attempts, &r.LastAttemptAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando capa de artista: %w", err)
	}
	return &r, nil
}

// MarkAttempt registra uma tentativa de busca automática — cria a linha se
// não existir, sempre incrementa attempts e atualiza last_attempt_at, mesmo
// que a busca acabe não encontrando nada (é esse timestamp que sustenta o
// cooldown em resolve.go).
func (s *Store) MarkAttempt(ctx context.Context, artistName string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO artist_covers (artist_name, attempts, last_attempt_at)
		VALUES ($1, 1, now())
		ON CONFLICT (artist_name) DO UPDATE
		SET attempts = artist_covers.attempts + 1, last_attempt_at = now(), updated_at = now()`,
		artistName)
	if err != nil {
		return fmt.Errorf("registrando tentativa de capa: %w", err)
	}
	return nil
}

// UpsertFound grava uma capa encontrada automaticamente. Nunca sobrescreve
// uma capa definida manualmente pelo admin nem uma capa que já exista
// (WHERE ...), mesmo que a busca automática já estivesse em voo quando o
// admin escolheu/enviou outra. applied=false indica que a gravação foi
// descartada — o chamador deve apagar o arquivo que acabou de criar.
func (s *Store) UpsertFound(ctx context.Context, artistName, coverPath, source string) (applied bool, err error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO artist_covers (artist_name, cover_path, source, is_manual)
		VALUES ($1, $2, $3, false)
		ON CONFLICT (artist_name) DO UPDATE
		SET cover_path = $2, source = $3, updated_at = now()
		WHERE NOT artist_covers.is_manual
		  AND (artist_covers.cover_path IS NULL OR artist_covers.cover_path = '')`,
		artistName, coverPath, source)
	if err != nil {
		return false, fmt.Errorf("gravando capa encontrada: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// IsReferenced diz se algum artista ainda aponta para coverPath — a edição
// de uma música pode copiar a capa para outro nome de artista (ver
// songs.carryArtistCover), deixando dois nomes no mesmo arquivo.
func (s *Store) IsReferenced(ctx context.Context, coverPath string) (bool, error) {
	var shared bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM artist_covers WHERE cover_path = $1)`, coverPath).Scan(&shared)
	return shared, err
}

// CurrentInDir devolve a capa atual de um artista cujo arquivo fica em
// /covers/artistas/<dir>/ — usado para redirecionar URLs de capas antigas
// (já apagadas, mas ainda presas em páginas abertas ou no "tocando agora")
// para a capa vigente do mesmo artista. "" se não houver.
func (s *Store) CurrentInDir(ctx context.Context, dir string) (string, error) {
	var path string
	err := s.pool.QueryRow(ctx, `
		SELECT cover_path FROM artist_covers
		WHERE starts_with(cover_path, $1)
		ORDER BY updated_at DESC LIMIT 1`, "/covers/artistas/"+dir+"/").Scan(&path)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return path, err
}

// SetManual grava uma capa escolhida explicitamente pelo admin — seja um
// upload direto ou uma capa candidata escolhida na busca forçada (ver
// artistcover.Resolver.ApplyCandidate) — e trava a busca automática: a
// partir daqui artistcover.Resolve nunca mais sobrescreve este artista.
// source identifica a origem só pra fins informativos (ex.: "manual",
// "deezer", "itunes", "wikidata"); "" vira "manual".
func (s *Store) SetManual(ctx context.Context, artistName, coverPath, source string) error {
	if source == "" {
		source = "manual"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO artist_covers (artist_name, cover_path, source, is_manual)
		VALUES ($1, $2, $3, true)
		ON CONFLICT (artist_name) DO UPDATE
		SET cover_path = $2, source = $3, is_manual = true, updated_at = now()`,
		artistName, coverPath, source)
	if err != nil {
		return fmt.Errorf("gravando capa manual: %w", err)
	}
	return nil
}

// SetDefault fixa a capa do artista na capa padrão do site (cover.DefaultCover)
// e trava a busca automática, pelo mesmo mecanismo de SetManual — usado pelo
// botão "Apagar capa" do admin pra descartar uma capa ruim (ex.: silhueta
// genérica salva antes do filtro de placeholder existir, ver
// isDeezerPlaceholder) sem que Resolve tente de novo na próxima música do
// artista.
func (s *Store) SetDefault(ctx context.Context, artistName, defaultCoverPath string) error {
	return s.SetManual(ctx, artistName, defaultCoverPath, "default")
}

// ClearManual remove a customização manual e reseta o cooldown, devolvendo
// a busca automática para este artista na próxima vez que uma música dele
// tocar. Retorna o path antigo (se houver) para o chamador apagar o arquivo
// em disco.
func (s *Store) ClearManual(ctx context.Context, artistName string) (*string, error) {
	var oldPath *string
	err := s.pool.QueryRow(ctx, `
		WITH old AS (SELECT cover_path FROM artist_covers WHERE artist_name = $1)
		UPDATE artist_covers
		SET cover_path = NULL, source = NULL, is_manual = false, attempts = 0,
		    last_attempt_at = NULL, updated_at = now()
		WHERE artist_name = $1
		RETURNING (SELECT cover_path FROM old)`, artistName).Scan(&oldPath)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("removendo capa manual: %w", err)
	}
	return oldPath, nil
}
