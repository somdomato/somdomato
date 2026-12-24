package httpserver

import (
	"context"
	"io"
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
)

// Um login só: quem entra com e-mail liga a conta do chat e vira uma pessoa só,
// com o mesmo papel por qualquer uma das duas entradas.
func TestSingleLogin(t *testing.T) {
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
	const email = "unico@example.invalid"
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE account = 'zeca' OR email = $1`, email)
		_, _ = pool.Exec(ctx, `DELETE FROM members WHERE account = 'zeca'`)
		_, _ = pool.Exec(ctx, `DELETE FROM admin_logs WHERE details->>'email' IN ('zeca', $1)`, email)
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
	registerContaRoutes(mux, app)
	do := func(method, path string, cookies []*http.Cookie, form url.Values, header ...string) (*http.Response, string) {
		t.Helper()
		if form == nil {
			form = url.Values{}
		}
		form.Set("csrf_token", "c")
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("HX-Request", "true")
		for i := 0; i < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		r.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "c"})
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		body, _ := io.ReadAll(w.Result().Body)
		return w.Result(), string(body)
	}
	session := func(res *http.Response) []*http.Cookie {
		for _, c := range res.Cookies() {
			if c.Name == sessionCookieName && c.MaxAge > 0 {
				return []*http.Cookie{c}
			}
		}
		return nil
	}
	enter := func(login, password string) []*http.Cookie {
		res, _ := do("POST", "/conta/entrar", nil, url.Values{"nick": {login}, "password": {password}})
		return session(res)
	}
	role := func(cookies []*http.Cookie) string {
		r := httptest.NewRequest("GET", "/admin", nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		if c := claimsFromRequest(app, r); c != nil {
			return c.Role
		}
		return ""
	}

	hash, _ := auth.HashPassword("senha-certa")
	if _, err := pool.Exec(ctx, `INSERT INTO users (name, email, password_hash, role) VALUES ('Chefe', $1, $2, 'super_admin')`, email, hash); err != nil {
		t.Fatal(err)
	}

	// Ouvinte: sem painel, e fora do histórico de logins.
	listener := enter("zeca", "viola123")
	if listener == nil || role(listener) != "" {
		t.Fatalf("ouvinte: cookies %v papel %q", listener, role(listener))
	}
	if ok, err := app.Auth.IsPanelLogin(ctx, "zeca"); ok || err != nil {
		t.Errorf("login de ouvinte no histórico: %v %v", ok, err)
	}
	if _, body := do("GET", "/admin/login", listener, nil); !strings.Contains(body, "não tem acesso ao painel") {
		t.Error("login do painel não explica que a conta não tem papel")
	}

	// O login do site também serve para o e-mail, e já vale no painel.
	if enter(email, "errada") != nil {
		t.Error("senha errada entrou")
	}
	boss := enter(email, "senha-certa")
	if role(boss) != "super_admin" {
		t.Fatalf("e-mail pelo site: %q", role(boss))
	}
	if _, body := do("GET", "/conta/botao", boss, nil); !strings.Contains(body, "Chefe") || strings.Contains(body, "hidden") {
		t.Errorf("cabeçalho sem conta ligada: %s", body)
	}
	if _, body := do("GET", "/admin/usuarios?q=chefe", boss, nil); !strings.Contains(body, "Ligar minha conta do chat") || strings.Contains(body, "Criar admin") {
		t.Error("lista de usuários não oferece ligar a conta")
	}

	// Ligar exige sessão de e-mail e a senha do chat.
	link := func(cookies []*http.Cookie, password string) string {
		_, body := do("POST", "/conta/ligar", cookies, url.Values{"nick": {"ZECA"}, "password": {password}})
		return body
	}
	if body := link(nil, "viola123"); !strings.Contains(body, "expirou") {
		t.Errorf("visitante ligando: %s", body)
	}
	if body := link(boss, "errada"); !strings.Contains(body, "incorretos") || role(listener) != "" {
		t.Errorf("senha errada ligando: %s", body)
	}
	if body := link(boss, "viola123"); !strings.Contains(body, "Agora é uma conta só: Zeca") || !strings.Contains(body, "Super Admin") {
		t.Fatalf("ligar: %s", body)
	}

	// As duas entradas, e a sessão de ouvinte já aberta, são a mesma pessoa.
	for name, c := range map[string][]*http.Cookie{"e-mail": boss, "sessão antiga": listener, "apelido": enter("zeca", "viola123")} {
		if got := role(c); got != "super_admin" {
			t.Errorf("%s: papel %q", name, got)
		}
		res, body := do("GET", "/conta/chat-token", c, nil, "Origin", "https://irc.somdomato.com")
		if res.StatusCode != http.StatusOK || !strings.Contains(body, `"account":"Zeca"`) {
			t.Errorf("%s no chat: %d %s", name, res.StatusCode, body)
		}
	}
	if list, total, _, err := app.Auth.People(ctx, "zeca", 1, 10); err != nil || total != 1 || list[0].Email != email || list[0].Role != "super_admin" {
		t.Errorf("lista = %+v %d %v", list, total, err)
	}
	if res, _ := do("POST", "/admin/usuarios/chat/papel", boss, url.Values{"nick": {"zeca"}, "role": {"user"}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("mudar o próprio papel: %d", res.StatusCode)
	}
	if res, _ := do("POST", "/admin/usuarios", boss, url.Values{"name": {"X"}, "email": {"x@example.invalid"}, "password": {"12345678"}, "role": {"admin"}}); res.StatusCode != http.StatusConflict {
		t.Errorf("segundo cadastro por e-mail: %d", res.StatusCode)
	}

	// Sair encerra tudo; de dentro do painel, volta para a página inicial.
	res, _ := do("POST", "/conta/sair", boss, nil, "HX-Current-URL", "https://somdomato.com/admin/usuarios")
	cleared := 0
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 {
			cleared++
		}
	}
	if cleared != 2 || res.Header.Get("HX-Redirect") != "/" {
		t.Errorf("sair: %d cookies, %v", cleared, res.Header)
	}

	// Tirar o papel mantém o e-mail da pessoa e fecha o painel nas duas entradas.
	if err := app.Auth.RevokeAccountRole(ctx, "Zeca"); err != nil {
		t.Fatal(err)
	}
	if role(boss) != "" || role(listener) != "" {
		t.Error("papel tirado ainda abre o painel")
	}

	// Ao ligar uma conta que já tinha papel, fica o maior; e-mail de outro não se toma.
	if _, err := pool.Exec(ctx, `UPDATE users SET account = NULL, role = 'locutor' WHERE email = $1`, email); err != nil {
		t.Fatal(err)
	}
	if err := app.Auth.SetAccountRole(ctx, "Zeca", "admin"); err != nil {
		t.Fatal(err)
	}
	boss = enter(email, "senha-certa")
	link(boss, "viola123")
	if role(boss) != "admin" {
		t.Errorf("maior papel: %q", role(boss))
	}
}
