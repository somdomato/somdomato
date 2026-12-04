// Package lyrics lê as letras das músicas (tabela song_lyrics).
//
// Preparação: hoje só existe a leitura, usada pela página da música (que
// mostra a letra quando houver). Ainda NÃO há forma de gravar letras — nem
// painel no admin, nem busca automática. Quando isso for implementado:
//   - a gravação deve fazer upsert por song_id, preenchendo source e
//     source_url (de onde a letra veio) e, se houver, synced_lrc;
//   - a home pode mostrar a letra da música tocando agora buscando por
//     NowPlaying.ID (de preferência a synced_lrc, acompanhando o tempo), e
//     o broadcast SSE "song-changed-<genre>" é o gancho para trocá-la.
package lyrics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Lyrics é a letra de uma música.
type Lyrics struct {
	SongID int64
	Text   string
	// SyncedLRC é a letra sincronizada (formato LRC), opcional.
	SyncedLRC string
	Language  string
	Source    string
	SourceURL string
	UpdatedAt time.Time
}

// Lines quebra a letra em linhas para exibição (preservando as linhas em
// branco entre estrofes).
func (l Lyrics) Lines() []string {
	return strings.Split(strings.ReplaceAll(strings.TrimSpace(l.Text), "\r\n", "\n"), "\n")
}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Get devolve a letra da música, ou nil se ainda não houver.
func (s *Store) Get(ctx context.Context, songID int64) (*Lyrics, error) {
	l := Lyrics{SongID: songID}
	err := s.pool.QueryRow(ctx, `
		SELECT lyrics, synced_lrc, language, source, source_url, updated_at
		FROM song_lyrics WHERE song_id = $1`, songID).
		Scan(&l.Text, &l.SyncedLRC, &l.Language, &l.Source, &l.SourceURL, &l.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando letra da música: %w", err)
	}
	return &l, nil
}
