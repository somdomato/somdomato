// Package members guarda o que o site sabe dos ouvintes com conta: o nome e o
// avatar. A conta em si (e a senha) é do Ergo, ver internal/ergo.
package members

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Key é a forma do nome usada como chave: o IRC não diferencia maiúsculas.
func Key(name string) string { return strings.ToLower(name) }

// Avatar devolve o arquivo do avatar, ou "" se a pessoa não tem um.
func (s *Store) Avatar(ctx context.Context, name string) (string, error) {
	var file string
	err := s.pool.QueryRow(ctx, `SELECT avatar FROM members WHERE account = $1`, Key(name)).Scan(&file)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("buscando avatar: %w", err)
	}
	return file, nil
}

// Touch registra a conta, para ela constar em /admin/usuarios.
func (s *Store) Touch(ctx context.Context, name string) error {
	if _, err := s.pool.Exec(ctx, `INSERT INTO members (account, name) VALUES ($1, $2)
		ON CONFLICT (account) DO NOTHING`, Key(name), name); err != nil {
		return fmt.Errorf("registrando conta: %w", err)
	}
	return nil
}

// SetAvatar troca o avatar ("" remove) e devolve o arquivo anterior.
func (s *Store) SetAvatar(ctx context.Context, name, file string) (old string, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO members (account, name) VALUES ($1, $2)
			ON CONFLICT (account) DO NOTHING`, Key(name), name); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT avatar FROM members WHERE account = $1 FOR UPDATE`, Key(name)).Scan(&old); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE members SET avatar = $2, name = $3 WHERE account = $1`, Key(name), file, name)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("gravando avatar: %w", err)
	}
	return old, nil
}

// Member é um ouvinte com avatar, para a listagem do painel.
type Member struct{ Name, Avatar string }

// WithAvatar lista quem tem avatar, filtrando por parte do nome ("" = todos).
// actual é a página devolvida, já limitada às que existem.
func (s *Store) WithAvatar(ctx context.Context, search string, page, perPage int) (list []Member, total, actual int, err error) {
	const where = ` FROM members WHERE avatar <> '' AND strpos(account, $1) > 0`
	search = Key(search)
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+where, search).Scan(&total); err != nil {
		return nil, 0, 1, fmt.Errorf("contando avatares: %w", err)
	}
	page = max(1, min(page, (total+perPage-1)/perPage))
	rows, err := s.pool.Query(ctx, `SELECT name, avatar`+where+` ORDER BY account LIMIT $2 OFFSET $3`, search, perPage, (page-1)*perPage)
	if err != nil {
		return nil, total, page, fmt.Errorf("listando avatares: %w", err)
	}
	list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Member])
	if err != nil {
		return nil, total, page, fmt.Errorf("lendo avatares: %w", err)
	}
	return list, total, page, nil
}
