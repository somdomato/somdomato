package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/somdomato/somdomato/api/internal/members"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
)

// Person é uma linha de /admin/usuarios: um usuário do painel com e-mail (ID)
// ou uma conta do chat (Account). ID é 0 para quem só é ouvinte.
type Person struct {
	ID        int64
	Name      string
	Email     string
	Account   string
	Avatar    string
	Role      string
	CreatedAt time.Time
}

const peopleSQL = `WITH people AS (
	SELECT u.id, coalesce(m.name, u.name) AS name, coalesce(u.email, '') AS email, coalesce(u.account, '') AS account,
		coalesce(m.avatar, '') AS avatar, u.role, coalesce(m.created_at, u.created_at) AS created_at
	FROM users u LEFT JOIN members m ON m.account = u.account
	UNION ALL
	SELECT 0, m.name, '', m.account, m.avatar, 'user', m.created_at
	FROM members m WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.account = m.account)
) `

// People lista quem tem papel e, depois, os ouvintes, filtrando por parte do
// nome ou e-mail ("" = todos). actual é a página devolvida, já limitada às
// que existem.
func (s *Store) People(ctx context.Context, search string, page, perPage int) (list []Person, total, actual int, err error) {
	const where = ` FROM people WHERE strpos(lower(name), $1) > 0 OR strpos(lower(email), $1) > 0`
	search = strings.ToLower(search)
	if err := s.pool.QueryRow(ctx, peopleSQL+`SELECT count(*)`+where, search).Scan(&total); err != nil {
		return nil, 0, 1, fmt.Errorf("contando usuários: %w", err)
	}
	page = max(1, min(page, (total+perPage-1)/perPage))
	rows, err := s.pool.Query(ctx, peopleSQL+`SELECT id, name, email, account, avatar, role, created_at`+where+`
		ORDER BY role = 'user', lower(name), id, account LIMIT $2 OFFSET $3`, search, perPage, (page-1)*perPage)
	if err != nil {
		return nil, total, page, fmt.Errorf("listando usuários: %w", err)
	}
	list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Person])
	if err != nil {
		return nil, total, page, fmt.Errorf("lendo usuários: %w", err)
	}
	return list, total, page, nil
}

// SetAccountRole dá um papel a uma conta do chat, que passa a constar na lista.
func (s *Store) SetAccountRole(ctx context.Context, name string, role rbac.Role) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO members (account, name) VALUES ($1, $2)
			ON CONFLICT (account) DO NOTHING`, members.Key(name), name); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO users (name, account, password_hash, role) VALUES ($2, $1, '', $3)
			ON CONFLICT (account) DO UPDATE SET role = excluded.role, updated_at = now()`, members.Key(name), name, string(role))
		return err
	})
	if err != nil {
		return fmt.Errorf("gravando papel da conta do chat: %w", err)
	}
	return nil
}

// RevokeAccountRole volta a conta para Ouvinte. Não depende do Ergo, para
// valer também com o chat fora do ar ou a conta suspensa.
func (s *Store) RevokeAccountRole(ctx context.Context, name string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM users WHERE account = $1`, members.Key(name)); err != nil {
		return fmt.Errorf("tirando papel da conta do chat: %w", err)
	}
	return nil
}

// AccountUser devolve o usuário do painel ligado a uma conta do chat, ou nil
// se ela não tem papel. Quem chama já conferiu a senha no Ergo.
func (s *Store) AccountUser(ctx context.Context, name string) (*models.User, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM users WHERE account = $1`, members.Key(name)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando conta do chat: %w", err)
	}
	return s.GetUserByID(ctx, id)
}
