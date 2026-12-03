// Package auth cuida de hashing de senha, emissão/validação de JWT de
// sessão e consulta de permissões por papel — porta de src/lib/password.ts,
// src/lib/session.ts e src/lib/permissions.ts.
package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
	"golang.org/x/crypto/bcrypt"
)

const SessionTTL = 8 * time.Hour

var ErrInvalidCredentials = errors.New("credenciais inválidas")

// --- Senhas -----------------------------------------------------------

func HashPassword(plain string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("gerando hash de senha: %w", err)
	}
	return string(hash), nil
}

func VerifyPassword(hash, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

// --- JWT de sessão ------------------------------------------------------

type Claims struct {
	UserID int64  `json:"uid"`
	Role   string `json:"role"`
	jwt.RegisteredClaims
}

func IssueToken(secret string, userID int64, role string) (string, error) {
	now := time.Now()
	claims := Claims{
		UserID: userID,
		Role:   role,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(SessionTTL)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func ParseToken(secret, tokenString string) (*Claims, error) {
	var claims Claims
	token, err := jwt.ParseWithClaims(tokenString, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("método de assinatura inesperado: %v", t.Header["alg"])
		}
		return []byte(secret), nil
	})
	if err != nil || !token.Valid {
		return nil, fmt.Errorf("token inválido: %w", err)
	}
	return &claims, nil
}

// --- Usuários -------------------------------------------------------------

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) Authenticate(ctx context.Context, email, password string) (*models.User, error) {
	var u models.User
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, email, password_hash, role, created_at FROM users WHERE email = $1`, email).
		Scan(&u.ID, &u.Name, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if err == pgx.ErrNoRows {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("buscando usuário: %w", err)
	}
	if !VerifyPassword(u.PasswordHash, password) {
		return nil, ErrInvalidCredentials
	}
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*models.User, error) {
	var u models.User
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, email, password_hash, role, created_at FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Name, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando usuário por id: %w", err)
	}
	return &u, nil
}

// GetPermissionsForRole lê `role_permissions` (seed default aplicado na
// migration; customizável depois pelo admin via `users:manage`).
func (s *Store) GetPermissionsForRole(ctx context.Context, role string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT permission FROM role_permissions WHERE role = $1`, role)
	if err != nil {
		return nil, fmt.Errorf("consultando permissões: %w", err)
	}
	defer rows.Close()

	var perms []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		perms = append(perms, p)
	}
	return perms, rows.Err()
}

func HasPermission(perms []string, want rbac.Permission) bool {
	for _, p := range perms {
		if p == string(want) {
			return true
		}
	}
	return false
}

// --- Bootstrap --------------------------------------------------------

// EnsureSuperAdmin cria um usuário super_admin com os dados informados se
// ainda não existir nenhum. Roda a cada boot e é idempotente: com um
// super_admin já cadastrado (ou o e-mail já usado por outro usuário) não
// faz nada. Retorna true quando criou o usuário.
func (s *Store) EnsureSuperAdmin(ctx context.Context, name, email, password string) (bool, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE role = $1)`, string(rbac.RoleSuperAdmin)).Scan(&exists); err != nil {
		return false, fmt.Errorf("verificando super_admin: %w", err)
	}
	if exists {
		return false, nil
	}

	hash, err := HashPassword(password)
	if err != nil {
		return false, err
	}
	// O WHERE NOT EXISTS repete a checagem na mesma instrução para não
	// criar dois super_admins se dois processos subirem ao mesmo tempo.
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO users (name, email, password_hash, role)
		SELECT $1, $2, $3, $4
		WHERE NOT EXISTS (SELECT 1 FROM users WHERE role = $4)
		ON CONFLICT (email) DO NOTHING`, name, email, hash, string(rbac.RoleSuperAdmin))
	if err != nil {
		return false, fmt.Errorf("criando super_admin: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
