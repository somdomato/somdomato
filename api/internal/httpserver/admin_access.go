// Acessos e banimentos: relatório de quem visita o site e ouve a stream em
// /admin/estatisticas, bloqueio dos banidos no site e a consulta que o Nginx
// faz antes de liberar a stream (ver internal/access).
package httpserver

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

const accessPerPage = 20

func registerAccessRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /internal/stream/acesso", handleStreamAccess(app))
	mux.HandleFunc("GET /admin/estatisticas/acessos", requirePermission(app, rbac.PermStatsView, handleAdminAccess(app)))
	mux.HandleFunc("GET /admin/estatisticas/bans", requirePermission(app, rbac.PermStatsView, handleAdminBans(app)))
	mux.HandleFunc("POST /admin/estatisticas/bans", requirePermission(app, rbac.PermBansManage, requireCSRF(handleAdminBanAdd(app))))
	mux.HandleFunc("POST /admin/estatisticas/bans/{id}/remover", requirePermission(app, rbac.PermBansManage, requireCSRF(handleAdminBanRemove(app))))
}

// realIP é o IP do cliente visto pelo Nginx. X-Real-IP só vale quando a
// conexão vem do próprio servidor, e o Nginx sempre o sobrescreve — ao
// contrário do primeiro item de X-Forwarded-For, que o cliente escolhe.
func realIP(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, _ := netip.ParseAddr(host)
	peer = peer.Unmap().WithZone("")
	if peer.IsLoopback() {
		if ip, err := netip.ParseAddr(r.Header.Get("X-Real-IP")); err == nil {
			return ip.Unmap().WithZone("")
		}
	}
	return peer
}

// withSiteBans responde 403 a quem está banido do site. As rotas internas
// ficam de fora, e um administrador logado nunca perde o acesso (ex.:
// viajando para uma região banida).
func withSiteBans(app *App, next http.Handler) http.Handler {
	if app.Access == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/internal/") &&
			app.Access.Banned(models.AccessSite, realIP(r), r.UserAgent()) && !isAdminRequest(app, r) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<!doctype html><html lang="pt-BR"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Acesso bloqueado</title><body style="margin:0;min-height:100vh;display:grid;place-items:center;background:#111318;color:#e5e5e5;font:16px system-ui;text-align:center"><main><h1>Acesso bloqueado</h1><p>Seu endereço não tem permissão para acessar este site.</p></main>`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleStreamAccess atende o auth_request do Nginx. Sem token: só revela a
// quem pergunta se o próprio IP está banido.
func handleStreamAccess(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if app.Access != nil && app.Access.Banned(models.AccessStream, realIP(r), r.UserAgent()) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func canManageBans(app *App, r *http.Request) bool {
	claims, ok := r.Context().Value(claimsCtxKey).(*auth.Claims)
	if !ok {
		return false
	}
	perms, err := app.Auth.GetPermissionsForRole(r.Context(), claims.Role)
	return err == nil && auth.HasPermission(perms, rbac.PermBansManage)
}

func handleAdminAccess(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		v := admintpl.AccessView{
			Kind:   models.AccessSite,
			Online: q.Get("situacao") == "online",
			Query:  strings.TrimSpace(q.Get("q")),
			CanBan: canManageBans(app, r),
		}
		if q.Get("tipo") == string(models.AccessStream) {
			v.Kind = models.AccessStream
		}
		page, _ := strconv.Atoi(q.Get("page"))
		list, total, page, err := app.Access.Sessions(r.Context(), v.Kind, v.Online, v.Query, page, accessPerPage)
		if err != nil {
			app.logStatsErr("carregando acessos", err)
			v.Error = "Não foi possível carregar os acessos."
		}
		v.Items = list
		v.Info = admintpl.StatsPageInfo{Page: page, PerPage: accessPerPage, Total: total}
		render(w, admintpl.AccessBody(v))
	}
}

func loadBansView(app *App, w http.ResponseWriter, r *http.Request) admintpl.BansView {
	v := admintpl.BansView{CanBan: canManageBans(app, r), CSRFToken: ensureCSRFCookie(w, r), GeoReady: app.Access.Geo.Ready(),
		Push: app.Access.PushStatus(), ViaCloudflare: r.Header.Get("Cf-Ray") != ""}
	bans, err := app.Access.Bans(r.Context())
	if err != nil {
		app.logStatsErr("carregando banimentos", err)
		v.Error = "Não foi possível carregar os banimentos."
	}
	v.Items = bans
	return v
}

func handleAdminBanAdd(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kind, value := r.FormValue("tipo"), r.FormValue("valor")
		// O diálogo da tabela manda "tipo|valor" pronto.
		if k, v, ok := strings.Cut(r.FormValue("alvo"), "|"); ok {
			kind, value = k, v
		}
		ban := models.AccessBan{
			Kind: models.BanKind(kind), Value: value,
			Site: r.FormValue("site") != "", Stream: r.FormValue("stream") != "",
			Reason: strings.TrimSpace(r.FormValue("motivo")),
		}
		claims := r.Context().Value(claimsCtxKey).(*auth.Claims)
		_ = app.Pool.QueryRow(r.Context(), `SELECT name FROM users WHERE id = $1`, claims.UserID).Scan(&ban.CreatedBy)

		covers, err := app.Access.Covers(ban, realIP(r), r.UserAgent())
		if err == nil && covers {
			err = errSelfBan
		}
		msg := ""
		if err != nil {
			msg = err.Error()
		} else if err := app.Access.AddBan(r.Context(), ban); err != nil {
			app.Log.Error("gravando banimento", "error", err)
			msg = "não foi possível gravar o banimento"
		} else {
			app.notifyBans()
			app.Log.Info("banimento criado", "kind", ban.Kind, "value", ban.Value, "user", claims.UserID)
		}
		renderBans(app, w, r, msg)
	}
}

var errSelfBan = errors.New("esse banimento atingiria você mesmo (seu IP, região ou navegador)")

func handleAdminBanRemove(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		msg := ""
		if err := app.Access.RemoveBan(r.Context(), id); err != nil {
			app.Log.Error("removendo banimento", "error", err)
			msg = "não foi possível remover o banimento"
		} else {
			app.notifyBans()
		}
		renderBans(app, w, r, msg)
	}
}

func renderBans(app *App, w http.ResponseWriter, r *http.Request, errMsg string) {
	v := loadBansView(app, w, r)
	if errMsg != "" {
		v.Error = "Erro: " + errMsg + "."
	}
	// As tabelas de acesso recarregam para mostrar quem ficou banido.
	w.Header().Set("HX-Trigger", "acessos-mudou")
	render(w, admintpl.BansBody(v))
}
