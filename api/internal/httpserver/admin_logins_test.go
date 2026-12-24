package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/models"
)

func TestAdminLoginFlow(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL não setada — pulando teste de integração")
	}
	if err := db.Migrate(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	const email = "teste-login@example.invalid"
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email)
		_, _ = pool.Exec(ctx, `DELETE FROM admin_logs WHERE details->>'email' = $1`, email)
	}
	clean()
	t.Cleanup(clean)
	hash, err := auth.HashPassword("senha-certa")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (name, email, password_hash, role) VALUES ('Teste', $1, $2, 'admin')`, email, hash); err != nil {
		t.Fatal(err)
	}

	loginLimiter = newIPRateLimiter(3, time.Minute)
	app := &App{Cfg: &config.Config{JWTSecret: "segredo"}, Pool: pool, Auth: auth.NewStore(pool), Log: slog.Default()}
	login := func(password string) *http.Response {
		form := url.Values{"email": {email}, "password": {password}, "remember": {"1"}}
		r := httptest.NewRequest("POST", "/admin/login", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handleAdminLoginSubmit(app)(w, r)
		return w.Result()
	}
	if got := login("errada").StatusCode; got != http.StatusUnauthorized {
		t.Fatalf("senha errada = %d", got)
	}
	res := login("senha-certa")
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("senha certa = %d", res.StatusCode)
	}
	var session *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == sessionCookieName {
			session = c
		}
	}
	if session == nil || session.MaxAge != int(auth.RememberTTL.Seconds()) || !session.HttpOnly {
		t.Fatalf("cookie de sessão = %+v", session)
	}

	visit := func() int {
		r := httptest.NewRequest("GET", "/admin", nil)
		r.AddCookie(session)
		w := httptest.NewRecorder()
		requireAuth(app, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })(w, r)
		return w.Code
	}
	if got := visit(); got != http.StatusOK {
		t.Fatalf("sessão válida = %d", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'user' WHERE email = $1`, email); err != nil {
		t.Fatal(err)
	}
	if got := visit(); got != http.StatusSeeOther {
		t.Errorf("papel sem painel = %d", got)
	}
	if got := login("senha-certa").StatusCode; got != http.StatusForbidden {
		t.Errorf("login sem painel = %d", got)
	}
	if got := login("senha-certa").StatusCode; got != http.StatusTooManyRequests {
		t.Errorf("acima do limite = %d", got)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email); err != nil {
		t.Fatal(err)
	}
	if got := visit(); got != http.StatusSeeOther {
		t.Errorf("usuário removido = %d", got)
	}

	list, _, _, err := app.Auth.Logins(ctx, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []models.LoginResult
	for _, l := range list {
		if l.Email == email {
			got = append(got, l.Result)
			if l.Name != "Teste" || l.IP != "192.0.2.1" {
				t.Errorf("registro = %+v", l)
			}
		}
	}
	if len(got) != 3 || got[0] != models.LoginDenied || got[1] != models.LoginOK || got[2] != models.LoginFailed {
		t.Errorf("histórico = %v", got)
	}
}
