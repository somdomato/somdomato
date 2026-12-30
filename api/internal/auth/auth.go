// Package auth cuida de hashing de senha, emissão/validação de JWT de
// sessão e consulta de permissões por papel — porta de src/lib/password.ts,
// src/lib/session.ts e src/lib/permissions.ts.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
	"golang.org/x/crypto/bcrypt"
)

const (
	// SessionTTL vale para o login sem "Manter conectado".
	SessionTTL = 8 * time.Hour
	// RememberTTL vale para o login com "Manter conectado"; é renovado com o
	// uso (ver NeedsRenewal), então só expira após 30 dias sem abrir o painel.
	RememberTTL = 30 * 24 * time.Hour
	renewAfter  = 24 * time.Hour
)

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

// Há uma sessão só, do site e do painel. Quem entra com o apelido do chat tem a
// conta em Subject; quem entra com e-mail tem UserID e PasswordTag. O papel vem
// sempre do banco, a cada pedido.
type Claims struct {
	UserID int64  `json:"uid,omitempty"`
	Role   string `json:"role,omitempty"`
	// Remember indica o login com "Manter conectado".
	Remember bool `json:"rem,omitempty"`
	// PasswordTag amarra o token à senha vigente: trocá-la encerra as sessões.
	PasswordTag string `json:"pwt,omitempty"`
	jwt.RegisteredClaims
}

// accountAudience marca as sessões abertas com a conta do chat. É a mesma do
// antigo cookie sdm_conta, que assim continua valendo até expirar.
const accountAudience = "conta"

// Account devolve a conta do chat com que a sessão foi aberta, ou "".
func (c *Claims) Account() string {
	if slices.Contains(c.Audience, accountAudience) {
		return c.Subject
	}
	return ""
}

// TTL devolve a validade de uma sessão com ou sem "Manter conectado".
func TTL(remember bool) time.Duration {
	if remember {
		return RememberTTL
	}
	return SessionTTL
}

func passwordTag(secret, passwordHash string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("session-password:" + passwordHash))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// ValidFor confere se o token pertence ao usuário e à senha atual dele.
func (c *Claims) ValidFor(secret string, u *models.User) bool {
	return u != nil && u.ID == c.UserID &&
		hmac.Equal([]byte(c.PasswordTag), []byte(passwordTag(secret, u.PasswordHash)))
}

// NeedsRenewal limita a renovação das sessões longas a uma por dia.
func (c *Claims) NeedsRenewal(now time.Time) bool {
	return c.Remember && c.IssuedAt != nil && now.Sub(c.IssuedAt.Time) > renewAfter
}

func IssueToken(secret string, u *models.User, remember bool) (string, error) {
	now := time.Now()
	claims := Claims{
		UserID:      u.ID,
		Role:        u.Role,
		Remember:    remember,
		PasswordTag: passwordTag(secret, u.PasswordHash),
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(TTL(remember))),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// IssueAccountToken abre a sessão de uma conta do chat, com ou sem papel.
func IssueAccountToken(secret, account string, remember bool) (string, error) {
	now := time.Now()
	return jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		Remember: remember,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   account,
			Audience:  jwt.ClaimStrings{accountAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(TTL(remember))),
		},
	}).SignedString([]byte(secret))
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

var dummyHash = sync.OnceValue(func() string {
	h, _ := HashPassword("x")
	return h
})

func (s *Store) Authenticate(ctx context.Context, email, password string) (*models.User, error) {
	var u models.User
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, email, coalesce(account, ''), password_hash, role, created_at FROM users WHERE email = $1`, email).
		Scan(&u.ID, &u.Name, &u.Email, &u.Account, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if err == pgx.ErrNoRows {
		// Gasta o mesmo tempo de uma senha errada: senão a resposta rápida
		// revelaria quais e-mails existem.
		VerifyPassword(dummyHash(), password)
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
		SELECT id, name, coalesce(email, ''), coalesce(account, ''), password_hash, role, created_at FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Name, &u.Email, &u.Account, &u.PasswordHash, &u.Role, &u.CreatedAt)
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
