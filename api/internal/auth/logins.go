package auth

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/somdomato/somdomato/api/models"
)

// loginRetention: mesmo prazo do histórico de acessos (ver access.retention),
// já que o registro guarda IP.
const loginRetention = 180 * 24 * time.Hour

// loginText limita um texto vindo do cliente e tira o que o Postgres recusa.
func loginText(s string, limit int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "")
	}
	return s
}

// RecordLogin grava uma tentativa de login em admin_logs e apaga as antigas.
// O nome vai junto para o registro continuar legível se o usuário for removido.
func (s *Store) RecordLogin(ctx context.Context, l models.AdminLogin) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO admin_logs (user_id, action, ip, details)
		SELECT u.id, $1, $2, jsonb_build_object('name', coalesce(u.name, ''), 'email', $3::text,
			'user_agent', $4::text, 'browser', $5::text, 'os', $6::text, 'place', $7::text)
		FROM (SELECT 1) one LEFT JOIN users u ON u.email = $3::text OR u.account = lower($3::text)`,
		string(l.Result), l.IP, loginText(l.Email, 254), loginText(l.UserAgent, 512), l.Browser, l.OS, l.Place)
	if err != nil {
		return fmt.Errorf("registrando login: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM admin_logs WHERE action = ANY($1) AND created_at < $2`,
		loginActions, time.Now().Add(-loginRetention)); err != nil {
		return fmt.Errorf("limpando histórico de logins: %w", err)
	}
	return nil
}

var loginActions = []string{string(models.LoginOK), string(models.LoginFailed), string(models.LoginDenied)}

// Logins devolve uma página do histórico, do mais recente ao mais antigo, com
// o total e a página efetiva (ajustada ao intervalo existente).
func (s *Store) Logins(ctx context.Context, page, perPage int) (list []models.AdminLogin, total, actual int, err error) {
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM admin_logs WHERE action = ANY($1)`, loginActions).Scan(&total); err != nil {
		return nil, 0, 1, fmt.Errorf("contando logins: %w", err)
	}
	page = max(1, min(page, (total+perPage-1)/perPage))
	rows, err := s.pool.Query(ctx, `
		SELECT action, created_at, coalesce(ip, ''), coalesce(details->>'name', ''), coalesce(details->>'email', ''),
			coalesce(details->>'user_agent', ''), coalesce(details->>'browser', ''), coalesce(details->>'os', ''),
			coalesce(details->>'place', '')
		FROM admin_logs WHERE action = ANY($1)
		ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`, loginActions, perPage, (page-1)*perPage)
	if err != nil {
		return nil, total, page, fmt.Errorf("consultando logins: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var l models.AdminLogin
		if err := rows.Scan(&l.Result, &l.At, &l.IP, &l.Name, &l.Email, &l.UserAgent, &l.Browser, &l.OS, &l.Place); err != nil {
			return nil, total, page, fmt.Errorf("lendo login: %w", err)
		}
		list = append(list, l)
	}
	return list, total, page, rows.Err()
}
