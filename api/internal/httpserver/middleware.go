package httpserver

import (
	"context"
	"crypto/subtle"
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

// withSecurityHeaders aplica a toda resposta os cabeçalhos que reduzem o dano de
// clickjacking (painel aberto num iframe de outro site) e de um arquivo enviado
// ser interpretado como outro tipo.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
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
		if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(app.Cfg.InternalRadioToken)) != 1 {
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

// legacySessionCookieName era a sessão dos ouvintes, à parte da do painel. Só é
// lida, para ninguém precisar entrar de novo; pode sair a partir de fevereiro
// de 2027, quando todos já expiraram.
const legacySessionCookieName = "sdm_conta"

func setCookie(w http.ResponseWriter, app *App, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: app.Cfg.IsProduction(), SameSite: http.SameSiteLaxMode,
	})
}

// startSession abre a sessão de quem entrou com e-mail.
func startSession(w http.ResponseWriter, app *App, user *models.User, remember bool) error {
	token, err := auth.IssueToken(app.Cfg.JWTSecret, user, remember)
	if err != nil {
		return err
	}
	saveSession(w, app, token, remember)
	return nil
}

// startAccountSession abre a sessão de quem entrou com a conta do chat.
func startAccountSession(w http.ResponseWriter, r *http.Request, app *App, account string, remember bool) error {
	token, err := auth.IssueAccountToken(app.Cfg.JWTSecret, account, remember)
	if err != nil {
		return err
	}
	saveSession(w, app, token, remember)
	if err := app.Members.Touch(r.Context(), account); err != nil {
		app.Log.Error("registrando conta", "error", err)
	}
	return nil
}

func saveSession(w http.ResponseWriter, app *App, token string, remember bool) {
	setCookie(w, app, sessionCookieName, token, int(auth.TTL(remember).Seconds()))
	setCookie(w, app, legacySessionCookieName, "", -1)
}

// endSession sai do site, do painel e do chat de uma vez.
func endSession(w http.ResponseWriter, app *App) {
	setCookie(w, app, sessionCookieName, "", -1)
	setCookie(w, app, legacySessionCookieName, "", -1)
}

// session é quem está logado.
type session struct {
	claims *auth.Claims
	user   *models.User // nil para quem é só ouvinte
	legacy bool         // veio do cookie antigo
}

// account é a conta do chat da pessoa, ou "" se ela só tem e-mail.
func (s *session) account() string {
	switch {
	case s == nil:
		return ""
	case s.claims.Account() != "":
		return s.claims.Account()
	}
	return s.user.Account
}

func (s *session) isAdmin() bool {
	return s != nil && s.user != nil && rbac.IsAdminRole(s.user.Role)
}

// renew reemite, uma vez por dia, a sessão de "Manter conectado".
func (s *session) renew(w http.ResponseWriter, r *http.Request, app *App) {
	if !s.legacy && !s.claims.NeedsRenewal(time.Now()) {
		return
	}
	var err error
	if account := s.claims.Account(); account != "" {
		err = startAccountSession(w, r, app, account, true)
	} else {
		err = startSession(w, app, s.user, true)
	}
	if err != nil {
		app.Log.Error("renovando sessão", "error", err)
	}
}

// currentSession valida o cookie e o confere com o banco: a sessão pode durar
// semanas, então usuário removido, papel alterado ou senha trocada precisam
// valer na hora. Só consulta o banco se a assinatura for válida. nil = visitante.
func currentSession(app *App, r *http.Request) *session {
	if s := sessionFromCookie(app, r, sessionCookieName); s != nil {
		return s
	}
	s := sessionFromCookie(app, r, legacySessionCookieName)
	if s != nil {
		s.legacy = true
	}
	return s
}

func sessionFromCookie(app *App, r *http.Request, name string) *session {
	cookie, err := r.Cookie(name)
	if err != nil {
		return nil
	}
	claims, err := auth.ParseToken(app.Cfg.JWTSecret, cookie.Value)
	if err != nil {
		return nil
	}
	if account := claims.Account(); account != "" {
		user, err := app.Auth.AccountUser(r.Context(), account)
		if err != nil {
			app.Log.Error("validando sessão", "error", err)
		}
		return &session{claims: claims, user: user}
	}
	user, err := app.Auth.GetUserByID(r.Context(), claims.UserID)
	if err != nil {
		app.Log.Error("validando sessão", "error", err)
		return nil
	}
	// Sem papel e sem conta do chat, não sobra nada em que estar logado.
	if !claims.ValidFor(app.Cfg.JWTSecret, user) || (user.Account == "" && !rbac.IsAdminRole(user.Role)) {
		return nil
	}
	return &session{claims: claims, user: user}
}

// adminClaims devolve as claims com o usuário e o papel atuais, ou nil se a
// pessoa não tem acesso ao painel.
func (s *session) adminClaims() *auth.Claims {
	if !s.isAdmin() {
		return nil
	}
	s.claims.UserID, s.claims.Role = s.user.ID, s.user.Role
	return s.claims
}

// claimsFromRequest devolve as claims de quem tem acesso ao painel, ou nil.
func claimsFromRequest(app *App, r *http.Request) *auth.Claims {
	return currentSession(app, r).adminClaims()
}

// requireAuth exige uma sessão válida, renova as de "Manter conectado" e
// injeta as claims no contexto.
func requireAuth(app *App, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := currentSession(app, r)
		claims := s.adminClaims()
		if claims == nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		s.renew(w, r, app)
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
