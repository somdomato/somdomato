package httpserver

import (
	"context"
	"fmt"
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
	"github.com/somdomato/somdomato/api/internal/members"
	"github.com/somdomato/somdomato/api/models"
)

func TestChatUsersInPanel(t *testing.T) {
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
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE account = 'zeca' OR email = 'papel@example.invalid'`)
		_, _ = pool.Exec(ctx, `DELETE FROM members WHERE account = 'zeca'`)
		_, _ = pool.Exec(ctx, `DELETE FROM admin_logs WHERE details->>'email' ILIKE 'zeca'`)
	}
	clean()
	t.Cleanup(clean)

	loginLimiter = newIPRateLimiter(100, time.Minute)
	active := true
	app := &App{
		Cfg: &config.Config{JWTSecret: "s"}, Pool: pool, Log: slog.Default(),
		Auth: auth.NewStore(pool), Members: members.NewStore(pool), Ergo: fakeErgo(t, &active),
	}
	mux := http.NewServeMux()
	registerAdminRoutes(mux, app)

	post := func(path string, session *http.Cookie, form url.Values) *http.Response {
		form.Set("csrf_token", "c")
		r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "c"})
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Result()
	}
	login := func(user, password string) (int, *http.Cookie) {
		res := post("/admin/login", nil, url.Values{"email": {user}, "password": {password}, "remember": {"1"}})
		for _, c := range res.Cookies() {
			if c.Name == sessionCookieName {
				return res.StatusCode, c
			}
		}
		return res.StatusCode, nil
	}
	role := func(session *http.Cookie, nick, role string) int {
		return post("/admin/usuarios/chat/papel", session, url.Values{"nick": {nick}, "role": {role}}).StatusCode
	}
	// allowed diz se a sessão ainda abre o painel.
	allowed := func(session *http.Cookie) bool {
		r := httptest.NewRequest("GET", "/admin/perfil", nil)
		r.AddCookie(session)
		return claimsFromRequest(app, r) != nil
	}

	hash, _ := auth.HashPassword("senha-certa")
	if _, err := pool.Exec(ctx, `INSERT INTO users (name, email, password_hash, role) VALUES ('Papel', 'papel@example.invalid', $1, 'admin')`, hash); err != nil {
		t.Fatal(err)
	}
	_, admin := login("papel@example.invalid", "senha-certa")
	if admin == nil {
		t.Fatal("login com e-mail parou de funcionar")
	}

	// Sem papel, a senha certa do chat não abre o painel.
	if code, c := login("zeca", "viola123"); code != http.StatusForbidden || c != nil {
		t.Errorf("ouvinte: %d", code)
	}
	if got := role(nil, "zeca", "admin"); got != http.StatusSeeOther {
		t.Errorf("visitante mudando papel: %d", got)
	}
	for nick, want := range map[string]int{"ninguem": http.StatusNotFound, "": http.StatusNotFound} {
		if got := role(admin, nick, "locutor"); got != want {
			t.Errorf("papel para %q: %d", nick, got)
		}
	}
	if got := role(admin, "zeca", "rei"); got != http.StatusBadRequest {
		t.Errorf("papel inválido: %d", got)
	}

	// Ouvinte adicionado pelo apelido entra na lista; depois ganha papel.
	if loc := post("/admin/usuarios/chat", admin, url.Values{"nick": {"ZECA"}, "role": {"user"}}).Header.Get("Location"); !strings.Contains(loc, "msg=ok") {
		t.Errorf("adicionar: %s", loc)
	}
	person := func() auth.Person {
		t.Helper()
		list, total, _, err := app.Auth.People(ctx, "zec", 1, 10)
		if err != nil || total != 1 || len(list) != 1 {
			t.Fatalf("lista = %v %d %v", list, total, err)
		}
		return list[0]
	}
	if p := person(); p.Name != "Zeca" || p.Account != "zeca" || p.Role != "user" {
		t.Errorf("ouvinte na lista: %+v", p)
	}
	if got := role(admin, "zeca", "locutor"); got != http.StatusNoContent {
		t.Fatalf("dar papel: %d", got)
	}
	if p := person(); p.Role != "locutor" || p.Name != "Zeca" {
		t.Errorf("locutor na lista: %+v", p)
	}

	if code, _ := login("zeca", "errada"); code != http.StatusUnauthorized {
		t.Errorf("senha errada: %d", code)
	}
	if code, _ := login("zeca", ""); code != http.StatusUnauthorized {
		t.Errorf("senha vazia: %d", code)
	}
	code, session := login("zEcA", "viola123")
	if code != http.StatusSeeOther || session == nil || !allowed(session) {
		t.Fatalf("login com a conta do chat: %d", code)
	}
	if got := role(session, "zeca", "super_admin"); got != http.StatusForbidden {
		t.Errorf("locutor se promovendo: %d", got)
	}
	logins, _, _, err := app.Auth.Logins(ctx, 1, 10)
	if err != nil || len(logins) == 0 || logins[0].Result != models.LoginOK || logins[0].Name != "Zeca" {
		t.Errorf("histórico = %+v %v", logins, err)
	}

	// Ninguém dá, tira ou configura um papel acima do próprio.
	if got := role(admin, "zeca", "super_admin"); got != http.StatusForbidden {
		t.Errorf("admin criando super admin: %d", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'super_admin' WHERE account = 'zeca'`); err != nil {
		t.Fatal(err)
	}
	if got := role(admin, "zeca", "user"); got != http.StatusForbidden {
		t.Errorf("admin rebaixando super admin: %d", got)
	}
	var zecaID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE account = 'zeca'`).Scan(&zecaID); err != nil {
		t.Fatal(err)
	}
	for path, form := range map[string]url.Values{
		fmt.Sprintf("/admin/usuarios/%d/papel", zecaID):       {"role": {"user"}},
		fmt.Sprintf("/admin/usuarios/%d/remover", zecaID):     {},
		"/admin/permissoes/super_admin/users:manage/alternar": {},
	} {
		if got := post(path, admin, form).StatusCode; got != http.StatusForbidden {
			t.Errorf("admin em %s: %d", path, got)
		}
	}
	ergo := app.Ergo
	app.Ergo = nil // com o Ergo ligado o cadastro direto já é recusado
	form := url.Values{"name": {"X"}, "email": {"papel2@example.invalid"}, "password": {"senha-longa-1"}, "role": {"super_admin"}}
	if got := post("/admin/usuarios", admin, form).StatusCode; got != http.StatusForbidden {
		t.Errorf("admin cadastrando super admin: %d", got)
	}
	app.Ergo = ergo
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'locutor' WHERE account = 'zeca'`); err != nil {
		t.Fatal(err)
	}

	// Tirar o papel vale na hora, mesmo com a conta suspensa no chat.
	active = false
	if got := role(admin, "zeca", "moderator"); got != http.StatusNotFound {
		t.Errorf("papel para conta suspensa: %d", got)
	}
	if got := role(admin, "zeca", "user"); got != http.StatusNoContent || allowed(session) {
		t.Errorf("tirar papel: %d, sessão aberta: %v", got, allowed(session))
	}
	if p := person(); p.Role != "user" {
		t.Errorf("voltou para a lista como %+v", p)
	}
}
