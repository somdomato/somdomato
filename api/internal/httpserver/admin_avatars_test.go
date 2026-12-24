package httpserver

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"log/slog"
	"mime/multipart"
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
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/internal/sse"
	"github.com/somdomato/somdomato/api/models"
)

func TestAdminAvatars(t *testing.T) {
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
		_, _ = pool.Exec(ctx, `DELETE FROM settings WHERE key = 'default_avatar'`)
		_, _ = pool.Exec(ctx, `DELETE FROM members WHERE account = 'zeca'`)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE email LIKE 'avatar-%@example.invalid'`)
	}
	clean()
	t.Cleanup(clean)

	active := true
	store := members.NewStore(pool)
	app := &App{
		Cfg: &config.Config{JWTSecret: "s", CoversDir: t.TempDir()}, Pool: pool, Log: slog.Default(),
		Auth: auth.NewStore(pool), Members: store, Settings: settings.NewStore(pool), Ergo: fakeErgo(t, &active),
		AvatarHub: sse.NewHub(),
	}
	mux := http.NewServeMux()
	registerAdminAvatarsRoutes(mux, app)
	mux.HandleFunc("GET /avatar/{nick}", handleAvatar(app))

	session := func(role string) *http.Cookie {
		u := &models.User{Email: "avatar-" + role + "@example.invalid", Role: role}
		if err := pool.QueryRow(ctx, `INSERT INTO users (name, email, password_hash, role) VALUES ('T', $1, 'x', $2) RETURNING id`, u.Email, role).Scan(&u.ID); err != nil {
			t.Fatal(err)
		}
		saved, err := app.Auth.GetUserByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		token, err := auth.IssueToken("s", saved, false)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: sessionCookieName, Value: token}
	}
	admin := session("admin")

	// post devolve o status e o código da mensagem do redirect.
	post := func(path string, cookie *http.Cookie, csrf, nick string, img []byte) (int, string) {
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		_ = m.WriteField("csrf_token", csrf)
		_ = m.WriteField("nick", nick)
		if img != nil {
			f, _ := m.CreateFormFile("avatar", "a.png")
			_, _ = f.Write(img)
		}
		m.Close()
		r := httptest.NewRequest("POST", path, &body)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "c"})
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		loc, _ := url.Parse(w.Header().Get("Location"))
		return w.Code, loc.Query().Get("msg")
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewGray(image.Rect(0, 0, 50, 50)))
	img := buf.Bytes()
	const save, remove = "/admin/avatares", "/admin/avatares/remover"
	const saveDef, removeDef = "/admin/avatares/padrao", "/admin/avatares/padrao/remover"

	for name, cookie := range map[string]*http.Cookie{"visitante": nil, "moderador": session("moderator")} {
		for _, path := range []string{save, remove, saveDef, removeDef} {
			if code, msg := post(path, cookie, "c", "zeca", img); msg != "" || (cookie != nil && code != http.StatusForbidden) {
				t.Errorf("%s em %s: %d %q", name, path, code, msg)
			}
		}
	}
	if code, _ := post(save, admin, "outro", "zeca", img); code != http.StatusForbidden {
		t.Errorf("CSRF errado: %d", code)
	}
	for _, tc := range []struct {
		nick string
		img  []byte
		want string
	}{
		{"ninguem", img, "conta"}, {"", img, "conta"}, {"zeca", nil, "imagem"},
		{"zeca", []byte("<svg/>"), "imagem"}, {"ZECA", img, "salvo"},
	} {
		if _, msg := post(save, admin, "c", tc.nick, tc.img); msg != tc.want {
			t.Errorf("salvar %q: %q, esperado %q", tc.nick, msg, tc.want)
		}
	}

	list, total, page, err := store.WithAvatar(ctx, "ZEC", 99, 10)
	if err != nil || total != 1 || page != 1 || len(list) != 1 || list[0].Name != "Zeca" {
		t.Fatalf("lista = %v %d %d %v", list, total, page, err)
	}
	if list, _, _, _ := store.WithAvatar(ctx, "%", 1, 10); len(list) != 0 {
		t.Error("% não pode valer como curinga")
	}
	file := members.AvatarPath(app.Cfg.CoversDir, list[0].Avatar)
	if !fileExistsOnDisk(file) {
		t.Fatal("arquivo não foi gravado")
	}

	// Remover funciona mesmo com a conta suspensa, e apaga o arquivo.
	active = false
	if _, msg := post(save, admin, "c", "zeca", img); msg != "conta" {
		t.Errorf("salvar em conta suspensa: %q", msg)
	}
	if _, msg := post(remove, admin, "c", "zeca", nil); msg != "removido" || fileExistsOnDisk(file) {
		t.Errorf("remover: %q", msg)
	}
	if got, _ := store.Avatar(ctx, "zeca"); got != "" {
		t.Errorf("avatar continua no banco: %q", strings.TrimSpace(got))
	}

	// Avatar padrão: vale para quem não tem um; sem ele, volta a inicial.
	get := func(nick, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/avatar/"+nick, nil)
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
			r.Header.Set("If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if ct := get("zeca", "").Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("sem padrão: %q", ct)
	}
	if _, msg := post(saveDef, admin, "c", "", []byte("x")); msg != "imagem" {
		t.Errorf("padrão inválido: %q", msg)
	}
	if _, msg := post(saveDef, admin, "c", "", img); msg != "padrao" {
		t.Errorf("salvar padrão: %q", msg)
	}
	def, _ := app.Settings.GetDefaultAvatar(ctx)
	w := get("zeca", "")
	if ct := w.Header().Get("Content-Type"); w.Code != 200 || ct != "image/jpeg" {
		t.Errorf("com padrão: %d %q", w.Code, ct)
	}
	if code := get("zeca", w.Header().Get("ETag")).Code; code != http.StatusNotModified {
		t.Errorf("mesmo arquivo: %d", code)
	}
	// Quem tinha um avatar mais novo em cache precisa receber o padrão.
	if code := get("zeca", `"outro.jpg"`).Code; code != http.StatusOK {
		t.Errorf("arquivo diferente em cache: %d", code)
	}
	if _, msg := post(removeDef, admin, "c", "", nil); msg != "padrao-removido" || fileExistsOnDisk(members.AvatarPath(app.Cfg.CoversDir, def)) {
		t.Errorf("remover padrão: %q", msg)
	}
	if ct := get("zeca", "").Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("padrão removido: %q", ct)
	}
}
