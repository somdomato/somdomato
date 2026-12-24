package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
)

func withLogging(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Info("http", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

func withRecover(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Error("panic recuperado", "error", rec, "path", r.URL.Path)
				http.Error(w, "erro interno", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Flush repassa para o ResponseWriter subjacente — sem isso, statusRecorder
// quebra a asserção de tipo http.Flusher que o handler SSE depende para
// fazer streaming (ver api/internal/sse/sse.go).
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// --- Autenticação de rotas internas (Liquidsoap) ---------------------------

// requireInternalToken exige o header X-Internal-Token com o segredo
// compartilhado (RADIO_INTERNAL_TOKEN) — substitui a heurística de IP
// (isLocalRequest) do Next.js por um controle explícito, que funciona igual
// em dev (rede Podman) e produção (Liquidsoap chamando localhost).
func requireInternalToken(app *App, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Internal-Token")
		if token == "" || token != app.Cfg.InternalRadioToken {
			http.Error(w, `{"error":"acesso restrito"}`, http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// --- Autenticação/autorização de admin --------------------------------------

type ctxKey int

const claimsCtxKey ctxKey = iota

const sessionCookieName = "sdm_session"

func setSessionCookie(w http.ResponseWriter, token string, ttl time.Duration, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
}

// startSession emite o token do usuário e o grava no cookie de sessão.
func startSession(w http.ResponseWriter, app *App, user *models.User, remember bool) error {
	token, err := auth.IssueToken(app.Cfg.JWTSecret, user, remember)
	if err != nil {
		return err
	}
	setSessionCookie(w, token, auth.TTL(remember), app.Cfg.IsProduction())
	return nil
}

func clearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}

// claimsFromRequest devolve as claims de uma sessão válida, ou nil.
func claimsFromRequest(app *App, r *http.Request) *auth.Claims {
	claims, _ := sessionFromRequest(app, r)
	return claims
}

// sessionFromRequest valida o cookie e o confere com o banco: a sessão pode
// durar semanas, então usuário removido, papel alterado ou senha trocada
// precisam valer na hora. Só consulta o banco se a assinatura for válida.
func sessionFromRequest(app *App, r *http.Request) (*auth.Claims, *models.User) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return nil, nil
	}
	claims, err := auth.ParseToken(app.Cfg.JWTSecret, cookie.Value)
	if err != nil {
		return nil, nil
	}
	user, err := app.Auth.GetUserByID(r.Context(), claims.UserID)
	if err != nil {
		app.Log.Error("validando sessão", "error", err)
		return nil, nil
	}
	if !claims.ValidFor(app.Cfg.JWTSecret, user) || !rbac.IsAdminRole(user.Role) {
		return nil, nil
	}
	claims.Role = user.Role
	return claims, user
}

// requireAuth exige uma sessão válida, renova as de "Manter conectado" e
// injeta as claims no contexto.
func requireAuth(app *App, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, user := sessionFromRequest(app, r)
		if claims == nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		if claims.NeedsRenewal(time.Now()) {
			if err := startSession(w, app, user, true); err != nil {
				app.Log.Error("renovando sessão", "error", err)
			}
		}
		ctx := context.WithValue(r.Context(), claimsCtxKey, claims)
		next(w, r.WithContext(ctx))
	}
}

// requirePermission exige, além de sessão válida, a permissão informada
// (consultada em `role_permissions` — porta de permissions.ts).
func requirePermission(app *App, perm rbac.Permission, next http.HandlerFunc) http.HandlerFunc {
	return requireAuth(app, func(w http.ResponseWriter, r *http.Request) {
		claims := r.Context().Value(claimsCtxKey).(*auth.Claims)
		perms, err := app.Auth.GetPermissionsForRole(r.Context(), claims.Role)
		if err != nil {
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		if !auth.HasPermission(perms, perm) {
			http.Error(w, "acesso negado", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

// --- CSRF (necessário porque a sessão é um cookie JWT, não um bearer token) -

const csrfCookieName = "sdm_csrf"
const csrfFormField = "csrf_token"

func csrfTokenFromRequest(r *http.Request) string {
	cookie, err := r.Cookie(csrfCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// requireCSRF valida o padrão double-submit cookie: o valor enviado no
// corpo do formulário (campo csrf_token, injetado pelo template) precisa
// bater com o cookie — só um script rodando na própria origem consegue ler
// o cookie e reenviá-lo no corpo.
func requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next(w, r)
			return
		}
		cookieToken := csrfTokenFromRequest(r)
		formToken := r.FormValue(csrfFormField)
		if cookieToken == "" || formToken == "" || cookieToken != formToken {
			http.Error(w, "token CSRF inválido", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

const csrfHeaderName = "X-CSRF-Token"

// requireCSRFHeader é a variante de requireCSRF para chamadas fetch/JSON
// (ex.: curtir/descurtir no player): o card "tocando agora" é o mesmo HTML
// enviado a todos os ouvintes conectados via SSE, então não dá pra embutir
// um token por requisição nele como nos formulários — em vez disso o JS lê
// o cookie sdm_csrf (não é HttpOnly) e reenvia no header, mesma garantia do
// double-submit: só JS rodando na própria origem consegue ler o cookie.
func requireCSRFHeader(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookieToken := csrfTokenFromRequest(r)
		headerToken := r.Header.Get(csrfHeaderName)
		if cookieToken == "" || headerToken == "" || cookieToken != headerToken {
			http.Error(w, "token CSRF inválido", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}
