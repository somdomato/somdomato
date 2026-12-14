// Painel dos avisos (/admin/avisos): posição, estilo, duração e quais
// eventos geram aviso ao pedir ou enviar uma música (ver toast.go).
package httpserver

import (
	"net/http"
	"strconv"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/rbac"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

const adminToastPath = "/admin/avisos"

func registerAdminToastRoutes(mux *http.ServeMux, app *App) {
	perm := func(h http.HandlerFunc) http.HandlerFunc { return requirePermission(app, rbac.PermSiteManage, h) }
	mux.HandleFunc("GET "+adminToastPath, perm(handleAdminToastPage(app)))
	mux.HandleFunc("POST "+adminToastPath, perm(requireCSRF(handleAdminToastSave(app))))
}

func handleAdminToastPage(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// Lê do banco (não do cache) para mostrar exatamente o que está salvo.
		cfg := settings.DefaultToast()
		if app.Settings != nil {
			c, err := app.Settings.GetToast(ctx)
			if err != nil {
				app.Log.Error("lendo configuração dos avisos", "error", err)
			}
			cfg = c
		}
		page := admintpl.ToastSettingsPage{
			Enabled: cfg.Enabled, Position: cfg.Position, MobilePosition: cfg.MobilePosition, Style: cfg.Style,
			DurationSeconds: cfg.DurationSeconds, ErrorDurationSeconds: cfg.ErrorDurationSeconds, MaxVisible: cfg.MaxVisible,
			ShowProgress: cfg.ShowProgress, PauseOnHover: cfg.PauseOnHover, ShowClose: cfg.ShowClose, ShowCover: cfg.ShowCover,
			OnRequest: cfg.OnRequest, OnSend: cfg.OnSend, OnSendDone: cfg.OnSendDone,
			MinSeconds: settings.MinToastSeconds, MaxSeconds: settings.MaxToastSeconds,
			MinVisible: settings.MinToastVisible, MaxVisible2: settings.MaxToastVisible,
			CSRFToken: ensureCSRFCookie(w, r),
		}
		switch {
		case r.URL.Query().Get("ok") == "1":
			page.Notice = "Salvo. Os avisos já seguem a nova configuração."
		case r.URL.Query().Get("erro") == "config":
			page.Error = "Configuração inválida — confira os campos e tente de novo."
		}
		player := buildPlayerData(ctx, app, config.DefaultGenre)
		render(w, admintpl.ToastSettings(page, &player))
	}
}

// parseToastForm monta a configuração a partir do formulário do painel.
func parseToastForm(r *http.Request) (settings.Toast, error) {
	num := func(name string) (int, error) { return strconv.Atoi(r.FormValue(name)) }
	on := func(name string) bool { return r.FormValue(name) != "" }
	duration, err := num("duration_seconds")
	if err != nil {
		return settings.Toast{}, err
	}
	errDuration, err := num("error_duration_seconds")
	if err != nil {
		return settings.Toast{}, err
	}
	maxVisible, err := num("max_visible")
	if err != nil {
		return settings.Toast{}, err
	}
	cfg := settings.Toast{
		Enabled: on("enabled"), Position: r.FormValue("position"), MobilePosition: r.FormValue("mobile_position"),
		Style: r.FormValue("style"), DurationSeconds: duration, ErrorDurationSeconds: errDuration, MaxVisible: maxVisible,
		ShowProgress: on("show_progress"), PauseOnHover: on("pause_on_hover"), ShowClose: on("show_close"), ShowCover: on("show_cover"),
		OnRequest: on("on_request"), OnSend: on("on_send"), OnSendDone: on("on_send_done"),
	}
	return cfg, cfg.Validate()
}

func handleAdminToastSave(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := parseToastForm(r)
		if err == nil {
			err = app.Settings.SetToast(r.Context(), cfg)
		}
		if err != nil {
			app.Log.Warn("salvando configuração dos avisos", "error", err)
			http.Redirect(w, r, adminToastPath+"?erro=config", http.StatusSeeOther)
			return
		}
		app.toastCfg.Store(&cfg)
		http.Redirect(w, r, adminToastPath+"?ok=1", http.StatusSeeOther)
	}
}
