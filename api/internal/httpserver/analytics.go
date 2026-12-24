// Rastreamento de visitas/cliques/online para o painel de estatísticas
// (ver internal/analytics). Cada página pública chama trackPageView; o
// heartbeat do cliente (static/js/analytics.js) bate em /track/ping para
// manter o visitante marcado como online enquanto a aba fica aberta.
package httpserver

import (
	"net/http"
	"time"

	"github.com/somdomato/somdomato/api/internal/access"
	"github.com/somdomato/somdomato/api/models"
)

const visitorCookieName = "sdm_vid"

var (
	pingLimiter    = newIPRateLimiter(20, time.Minute)
	installLimiter = newIPRateLimiter(10, time.Minute)
)

func registerAnalyticsRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("POST /track/ping", withRateLimit(pingLimiter, handleTrackPing(app)))
	mux.HandleFunc("POST /track/install", withRateLimit(installLimiter, handleTrackInstall(app)))
}

// ensureVisitorID garante um cookie de identificação anônima e persistente
// (1 ano) — não é a sessão de login, só distingue "mesmo cliente" para
// diferenciar visitas (únicas) de cliques (todos os acessos).
func ensureVisitorID(w http.ResponseWriter, r *http.Request) string {
	if cookie, err := r.Cookie(visitorCookieName); err == nil && cookie.Value != "" {
		return cookie.Value
	}
	id := randomToken(16)
	http.SetCookie(w, &http.Cookie{
		Name:     visitorCookieName,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((365 * 24 * time.Hour).Seconds()),
	})
	return id
}

// trackPageView registra o pageview em background — não deve atrasar nem
// derrubar a resposta da página caso o banco esteja lento.
func trackPageView(app *App, w http.ResponseWriter, r *http.Request, path string) {
	visitorID := ensureVisitorID(w, r)
	_, cookieErr := r.Cookie(visitorCookieName)
	hit := access.SiteHit{
		VisitorID: visitorID, Returned: cookieErr == nil, IP: realIP(r),
		UserAgent: r.UserAgent(), Path: path, Click: true,
	}
	go func() {
		if app.Access != nil {
			if err := app.Access.RecordSite(app.backgroundContext(), hit); err != nil {
				app.Log.Error("registrando acesso", "error", err)
			}
		}
		if err := app.Analytics.Track(app.backgroundContext(), visitorID, path); err != nil {
			app.Log.Error("registrando pageview", "error", err, "path", path)
		}
	}()
}

// handleTrackInstall registra a instalação do app (static/js/install.js).
// Responde erro se não gravar: o cliente tenta de novo na próxima abertura.
func handleTrackInstall(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		platform := r.URL.Query().Get("platform")
		cookie, err := r.Cookie(visitorCookieName)
		if err != nil || cookie.Value == "" || !models.IsValidInstallPlatform(platform) {
			http.Error(w, "requisição inválida", http.StatusBadRequest)
			return
		}
		if err := app.Analytics.RecordInstall(r.Context(), cookie.Value, platform); err != nil {
			app.Log.Error("registrando instalação do app", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleTrackPing(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(visitorCookieName)
		if err != nil || cookie.Value == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		path := r.URL.Query().Get("path")
		if path == "" {
			path = "/"
		}
		if err := app.Analytics.Ping(r.Context(), cookie.Value, path); err != nil {
			app.Log.Error("registrando heartbeat de visitante", "error", err)
		}
		if app.Access != nil {
			if err := app.Access.RecordSite(r.Context(), access.SiteHit{
				VisitorID: cookie.Value, Returned: true, IP: realIP(r), UserAgent: r.UserAgent(), Path: path,
			}); err != nil {
				app.Log.Error("registrando acesso", "error", err)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
