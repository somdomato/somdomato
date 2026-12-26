// Adereços do logo em datas comemorativas: o que mostrar agora (embutido em
// toda página e em GET /adereco) e o bloco #aderecos de /admin/pagina-inicial.
// O calendário está em internal/ornaments.
package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/somdomato/somdomato/api/internal/ornaments"
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/rbac"
	"github.com/somdomato/somdomato/web/templates"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

const (
	adminOrnamentsPath = adminHomePath + "/aderecos"
	// ornamentsAnchor é o id do bloco na página e o código de ?ok=/?erro=.
	ornamentsAnchor = "aderecos"
)

func registerOrnamentRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /adereco", handleOrnament(app))

	perm := func(h http.HandlerFunc) http.HandlerFunc { return requirePermission(app, rbac.PermSiteManage, h) }
	// Endereço antigo, de quando era uma página própria.
	mux.Handle("GET /admin/aderecos", http.RedirectHandler(adminHomePath+"#"+ornamentsAnchor, http.StatusSeeOther))
	mux.HandleFunc("POST "+adminOrnamentsPath, perm(requireCSRF(handleAdminOrnamentsSave(app))))
}

// ornamentsConfig devolve a configuração em cache na memória — é lida em
// toda página e só muda quando o admin salva o painel.
func (app *App) ornamentsConfig(ctx context.Context) settings.Ornaments {
	if cfg := app.ornamentsCfg.Load(); cfg != nil {
		return *cfg
	}
	cfg := settings.DefaultOrnaments()
	if app.Settings != nil {
		c, err := app.Settings.GetOrnaments(ctx)
		if err != nil {
			app.Log.Warn("lendo configuração dos adereços", "error", err)
			return cfg // não cacheia: tenta o banco de novo na próxima
		}
		cfg = c
	}
	app.ornamentsCfg.Store(&cfg)
	return cfg
}

// logoOrnament é o adereço no ar em now e quando conferir de novo.
func (app *App) logoOrnament(now time.Time) templates.LogoOrnament {
	cfg := app.ornamentsConfig(context.Background())
	out := templates.LogoOrnament{CheckAt: ornaments.NextChange(now)}
	if cur, ok := ornaments.Current(now, cfg.Allows); ok {
		out.ID = cur.ID
	}
	return out
}

// handleOrnament atende static/js/adereco.js: páginas que ficam abertas por
// dias (é uma rádio) trocam o adereço à meia-noite sem precisar recarregar.
func handleOrnament(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		o := app.logoOrnament(time.Now())
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"src": o.Src(), "checkAt": o.CheckAt.UnixMilli()})
	}
}

// ornamentsSection monta o bloco dos adereços de /admin/pagina-inicial.
func (app *App) ornamentsSection(r *http.Request) admintpl.OrnamentsSection {
	// Lê do banco (não do cache) para mostrar exatamente o que está salvo.
	cfg := settings.DefaultOrnaments()
	if app.Settings != nil {
		c, err := app.Settings.GetOrnaments(r.Context())
		if err != nil {
			app.Log.Error("lendo configuração dos adereços", "error", err)
		}
		cfg = c
	}
	section := buildOrnamentsSection(cfg, time.Now())
	switch q := r.URL.Query(); {
	case q.Get("ok") == ornamentsAnchor:
		section.Notice = "Salvo. O logo já segue a nova configuração."
	case q.Get("erro") == ornamentsAnchor:
		section.Error = "Não foi possível salvar — tente de novo."
	}
	return section
}

func buildOrnamentsSection(cfg settings.Ornaments, now time.Time) admintpl.OrnamentsSection {
	section := admintpl.OrnamentsSection{Enabled: cfg.Enabled, LeadDays: ornaments.LeadDays}
	cur, live := ornaments.Current(now, cfg.Allows)
	for _, o := range ornaments.All {
		occ := o.Next(now)
		section.Items = append(section.Items, admintpl.OrnamentItem{
			ID: o.ID, Name: o.Name, Hint: o.Hint,
			// O interruptor da data é independente do geral.
			Enabled: settings.Ornaments{Enabled: true, Disabled: cfg.Disabled}.Allows(o.ID),
			Live:    live && cur.ID == o.ID,
			From:    occ.Start.Format("02/01"),
			Date:    occ.Date.Format("02/01/2006"),
		})
	}
	return section
}

// parseOrnamentsForm: o formulário manda os adereços ligados ("on"); o que
// não veio está desligado.
func parseOrnamentsForm(r *http.Request) (settings.Ornaments, error) {
	if err := r.ParseForm(); err != nil {
		return settings.Ornaments{}, err
	}
	on := map[string]bool{}
	for _, id := range r.PostForm["on"] {
		on[id] = true
	}
	cfg := settings.Ornaments{Enabled: r.PostForm.Get("enabled") != "", Disabled: []string{}}
	for _, o := range ornaments.All {
		if !on[o.ID] {
			cfg.Disabled = append(cfg.Disabled, o.ID)
		}
	}
	return cfg, nil
}

func handleAdminOrnamentsSave(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := parseOrnamentsForm(r)
		if err == nil {
			err = app.Settings.SetOrnaments(r.Context(), cfg)
		}
		if err != nil {
			app.Log.Warn("salvando configuração dos adereços", "error", err)
			redirectAdminHome(w, r, url.Values{"erro": {ornamentsAnchor}}, ornamentsAnchor)
			return
		}
		app.ornamentsCfg.Store(&cfg)
		redirectAdminHome(w, r, url.Values{"ok": {ornamentsAnchor}}, ornamentsAnchor)
	}
}
