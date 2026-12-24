package httpserver

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/access"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

const loginsPerPage = 50

// loginLimiter freia a adivinhação de senhas e impede que ela encha o histórico.
var loginLimiter = newIPRateLimiter(10, 5*time.Minute)

func registerAdminLoginsRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /admin/logins", requirePermission(app, rbac.PermLogsView, handleAdminLogins(app)))
}

// recordLogin grava a tentativa; uma falha aqui não impede o login.
func recordLogin(app *App, r *http.Request, email string, result models.LoginResult) {
	ip := realIP(r)
	l := models.AdminLogin{Result: result, Email: email, IP: ip.String(), UserAgent: r.UserAgent()}
	l.Browser, l.OS = access.ParseUserAgent(l.UserAgent)
	if app.Access != nil {
		loc := app.Access.Geo.Lookup(ip)
		var parts []string
		for _, s := range []string{loc.City, loc.Region, loc.Country} {
			if s != "" && (len(parts) == 0 || parts[len(parts)-1] != s) {
				parts = append(parts, s)
			}
		}
		l.Place = strings.Join(parts, ", ")
	}
	// Quem fecha a conexão logo após o envio também fica registrado.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := app.Auth.RecordLogin(ctx, l); err != nil {
		app.Log.Error("histórico de logins", "error", err)
	}
}

func handleAdminLogins(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		list, total, page, err := app.Auth.Logins(r.Context(), page, loginsPerPage)
		errMsg := ""
		if err != nil {
			app.Log.Error("carregando logins", "error", err)
			errMsg = "Não foi possível carregar o histórico."
		}
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.Logins(list, admintpl.StatsPageInfo{Page: page, PerPage: loginsPerPage, Total: total}, errMsg, &player))
	}
}
