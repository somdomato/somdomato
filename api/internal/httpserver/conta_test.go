package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/internal/ergo"
	"github.com/somdomato/somdomato/api/internal/sse"
)

// fakeErgo imita a API do Ergo com uma conta "Zeca"; active=false a suspende.
func fakeErgo(t *testing.T, active *bool) *ergo.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		out := map[string]any{"success": false}
		zeca := strings.EqualFold(in["accountName"], "zeca")
		switch r.URL.Path {
		case "/v1/check_auth":
			if zeca && in["passphrase"] == "viola123" {
				out = map[string]any{"success": true, "accountName": "Zeca"}
			}
		case "/v1/account_details":
			out["success"] = zeca && *active
			if zeca && *active {
				out["accountName"] = "Zeca"
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return ergo.New(srv.URL+"/", "tok", "segredo-chat")
}

func TestChatToken(t *testing.T) {
	active := true
	app := &App{Cfg: &config.Config{JWTSecret: "s", Env: "production"}, Log: slog.Default(), Ergo: fakeErgo(t, &active), Auth: offlineAuth(t)}
	session, err := auth.IssueAccountToken("s", "Zeca", true)
	if err != nil {
		t.Fatal(err)
	}
	get := func(origin, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/conta/chat-token", nil)
		r.Header.Set("Origin", origin)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		handleChatToken(app)(w, r)
		return w
	}
	const chat = "https://irc.somdomato.com"

	for _, origin := range []string{"", "null", "https://evil.example", "https://irc.somdomato.com.evil.example", "http://localhost:9080"} {
		if w := get(origin, session); w.Code != http.StatusForbidden || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("origem %q: %d", origin, w.Code)
		}
	}
	if w := get(chat, ""); w.Code != http.StatusNoContent {
		t.Errorf("visitante: %d", w.Code)
	}

	w := get(chat, session)
	var out struct{ Account, Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Account != "Zeca" || w.Header().Get("Access-Control-Allow-Origin") != chat {
		t.Fatalf("resposta = %d %s", w.Code, w.Body)
	}
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(out.Token, claims, func(*jwt.Token) (any, error) { return []byte("segredo-chat"), nil }); err != nil {
		t.Fatal(err)
	}
	exp, _ := claims.GetExpirationTime()
	if claims["preferred_username"] != "Zeca" || exp == nil || time.Until(exp.Time) > 10*time.Minute {
		t.Errorf("claims = %v", claims)
	}

	// Conta suspensa no chat: sem token, e a sessão do site cai.
	active = false
	w = get(chat, session)
	if w.Code != http.StatusNoContent || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("suspensa: %d %v", w.Code, w.Header())
	}
}

// offlineAuth simula o banco fora do ar: a conta do chat segue logada, sem papel.
func offlineAuth(t *testing.T) *auth.Store {
	pool, err := pgxpool.New(context.Background(), "postgres://x@127.0.0.1:1/x?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return auth.NewStore(pool)
}

func TestAccountSession(t *testing.T) {
	app := &App{Cfg: &config.Config{JWTSecret: "s"}, Log: slog.Default(), Auth: offlineAuth(t)}
	open := func(cookie, token string) *session {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: cookie, Value: token})
		return currentSession(app, r)
	}
	token, _ := auth.IssueAccountToken("s", "Zeca", true)
	for _, cookie := range []string{sessionCookieName, legacySessionCookieName} {
		if s := open(cookie, token); s.account() != "Zeca" || s.isAdmin() || s.legacy != (cookie == legacySessionCookieName) {
			t.Errorf("%s: %+v", cookie, s)
		}
	}
	forged, _ := auth.IssueAccountToken("outro", "Zeca", true)
	chat, _ := ergo.New("http://x", "t", "s").ChatToken("Zeca")
	for name, bad := range map[string]string{"assinatura errada": forged, "token do chat": chat, "lixo": "x"} {
		if s := open(sessionCookieName, bad); s != nil {
			t.Errorf("%s aceito como sessão", name)
		}
	}
}

func TestValidateRegistration(t *testing.T) {
	for _, tc := range []struct {
		nick, pass, confirm string
		ok                  bool
	}{
		{"Zeca_do-Mato", "viola123", "viola123", true},
		{"z", "viola123", "viola123", false},
		{"1zeca", "viola123", "viola123", false},
		{"zé", "viola123", "viola123", false},
		{"ze ca", "viola123", "viola123", false},
		{"SDM_12", "viola123", "viola123", false},
		{"Guest-1", "viola123", "viola123", false},
		{"zeca", "curta", "curta", false},
		{"zeca", "viola123", "viola124", false},
		{"zeca", "viola\n123", "viola\n123", false},
		{"zeca", strings.Repeat("a", 201), strings.Repeat("a", 201), false},
	} {
		if msg := validateRegistration(tc.nick, tc.pass, tc.confirm); (msg == "") != tc.ok {
			t.Errorf("%q/%q: %q", tc.nick, tc.pass, msg)
		}
	}
}

func TestInitialAvatarEscapes(t *testing.T) {
	if svg := initialAvatar("<script>"); strings.Contains(svg, "><<") || !strings.Contains(svg, "&lt;") {
		t.Error(svg)
	}
}

func TestContaRequiresCSRF(t *testing.T) {
	active := true
	app := &App{Cfg: &config.Config{JWTSecret: "s"}, Log: slog.Default(), Ergo: fakeErgo(t, &active)}
	mux := http.NewServeMux()
	registerContaRoutes(mux, app)
	for _, path := range []string{"entrar", "cadastrar", "ligar", "sair", "avatar", "avatar/remover"} {
		r := httptest.NewRequest("POST", "/conta/"+path, strings.NewReader(url.Values{"nick": {"zeca"}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s sem CSRF = %d", path, w.Code)
		}
	}
}

func TestAvatarEvents(t *testing.T) {
	app := &App{Cfg: &config.Config{Env: "production"}, AvatarHub: sse.NewHub()}
	srv := httptest.NewServer(handleAvatarEvents(app))
	t.Cleanup(srv.Close) // depois do fim de t.Context(), que encerra os streams

	open := func(origin string) *http.Response {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL, nil)
		req.Header.Set("Origin", origin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	if got := open("https://exemplo.com").Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("origem de fora liberada: %q", got)
	}
	chat := open("https://chat.somdomato.com")
	if got := chat.Header.Get("Access-Control-Allow-Origin"); got != "https://chat.somdomato.com" {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}

	app.notifyAvatar("Zeca")
	want := "event: avatar\ndata: {\"nick\":\"zeca\"}\n\n"
	got := make([]byte, len(want))
	if _, err := io.ReadFull(chat.Body, got); err != nil || string(got) != want {
		t.Errorf("evento = %q (%v), esperado %q", got, err, want)
	}
}
