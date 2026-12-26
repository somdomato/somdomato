// Aplicativo instalável (PWA): a tela /app (versão simplificada do site, ver
// templates/app.templ), o manifesto e o service worker.
package httpserver

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/web"
	"github.com/somdomato/somdomato/web/templates"
	"github.com/somdomato/somdomato/web/templates/components"
)

// appGenreCookie guarda a última rádio ouvida no app (gravado por
// static/js/app.js): ao reabrir pelo ícone, start_url é sempre /app e o
// servidor já devolve a rádio certa, sem trocar de estação na tela.
const appGenreCookie = "sdm_app_genre"

func registerPWARoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /app", handleApp(app))
	mux.HandleFunc("GET /app/programacao", handleAppSchedule(app))
	mux.HandleFunc("GET /app/offline", handleAppOffline)
	mux.HandleFunc("GET /manifest.webmanifest", handleManifest)
	mux.HandleFunc("GET /sw.js", handleServiceWorker)
}

func appGenre(r *http.Request) config.Genre {
	if r.URL.Query().Get("genre") != "" {
		return genreFromQuery(r)
	}
	if c, err := r.Cookie(appGenreCookie); err == nil && config.IsValidGenre(c.Value) {
		return config.Genre(c.Value)
	}
	return config.DefaultGenre
}

func handleApp(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		trackPageView(app, w, r, "/app")
		ensureCSRFCookie(w, r) // curtir/descurtir (ver requireCSRFHeader)
		genre := appGenre(r)
		display, err := app.Settings.GetHomeDisplay(ctx)
		if err != nil {
			app.Log.Error("lendo configuração do chat", "error", err)
		}
		var chatURL string
		if display.ChatEnabled {
			chatURL = display.ChatClient.URL()
		}
		w.Header().Set("Cache-Control", "no-store")
		render(w, templates.App(templates.AppData{
			Player:   buildPlayerData(ctx, app, genre),
			Schedule: buildSchedule(ctx, app, genre),
			ChatURL:  chatURL,
		}))
	}
}

// handleAppSchedule devolve só as listas da aba Programação — carregado pelo
// htmx quando o ouvinte troca de rádio dentro do app.
func handleAppSchedule(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if redirectNonHTMXModal(w, r, "/app") {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		render(w, templates.AppSchedule(buildSchedule(r.Context(), app, genreFromQuery(r))))
	}
}

func buildSchedule(ctx context.Context, app *App, genre config.Genre) templates.AppScheduleData {
	out := templates.AppScheduleData{Genre: genre}
	var err error
	if out.Last, err = fetchRecentlyPlayed(ctx, app, string(genre), 10); err != nil {
		app.Log.Error("listando últimas do app", "error", err)
	}
	var queue []models.QueueEntry
	if queue, err = app.Queue.GetQueue(ctx, string(genre)); err != nil {
		app.Log.Error("listando próximas do app", "error", err)
	} else {
		out.Next = buildNextSongList(ctx, app, queue)
	}
	top, err := app.Songs.ListTopRequested(ctx, 10)
	if err != nil {
		app.Log.Error("listando top 10 do app", "error", err)
		out.Top10 = []components.TopRequestItem{}
	} else {
		out.Top10 = buildTop10List(top)
	}
	return out
}

func handleAppOffline(w http.ResponseWriter, _ *http.Request) {
	render(w, templates.AppOffline())
}

type manifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose,omitempty"`
}

type manifestScreenshot struct {
	Src        string `json:"src"`
	Sizes      string `json:"sizes"`
	Type       string `json:"type"`
	FormFactor string `json:"form_factor"`
	Label      string `json:"label"`
}

type manifestShortcut struct {
	Name  string         `json:"name"`
	URL   string         `json:"url"`
	Icons []manifestIcon `json:"icons"`
}

// webManifest: as imagens não levam ?v=AssetVersion de propósito. O Chrome
// trata URL nova de ícone como app alterado e refaria o pacote instalado a
// cada deploy. Como /static/ é cacheado como imutável, trocar uma imagem
// exige mudar o nome do arquivo.
var webManifest = map[string]any{
	"id":               "/app",
	"name":             "Rádio Som do Mato",
	"short_name":       "Som do Mato",
	"description":      "A rádio sertaneja da galera: ouça ao vivo e peça sua música.",
	"lang":             "pt-BR",
	"start_url":        "/app",
	"scope":            "/",
	"display":          "standalone",
	"orientation":      "portrait",
	"theme_color":      web.ThemeColor,
	"background_color": web.ThemeColor,
	"categories":       []string{"music", "entertainment"},
	"icons": []manifestIcon{
		{Src: "/static/images/app/icon-192.png", Sizes: "192x192", Type: "image/png"},
		{Src: "/static/images/app/icon-512.png", Sizes: "512x512", Type: "image/png"},
		{Src: "/static/images/app/icon-maskable-512.png", Sizes: "512x512", Type: "image/png", Purpose: "maskable"},
	},
	"screenshots": []manifestScreenshot{
		{Src: "/static/images/app/tela-ouvir.webp", Sizes: "780x1688", Type: "image/webp", FormFactor: "narrow", Label: "Cinco rádios sertanejas ao vivo"},
		{Src: "/static/images/app/tela-gaucha.webp", Sizes: "780x1688", Type: "image/webp", FormFactor: "narrow", Label: "Música gaúcha, modão, arrocha e romântico"},
	},
	"shortcuts": []manifestShortcut{
		{Name: "Pedir música", URL: "/app#pedir", Icons: []manifestIcon{{Src: "/static/images/app/icon-192.png", Sizes: "192x192", Type: "image/png"}}},
		{Name: "Chat", URL: "/app#chat", Icons: []manifestIcon{{Src: "/static/images/app/icon-192.png", Sizes: "192x192", Type: "image/png"}}},
		{Name: "Programação", URL: "/app#programacao", Icons: []manifestIcon{{Src: "/static/images/app/icon-192.png", Sizes: "192x192", Type: "image/png"}}},
	},
}

func handleManifest(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(webManifest)
}

// handleServiceWorker serve static/js/sw.js na raiz com a versão dos assets
// embutida: um deploy muda o conteúdo do arquivo, o navegador instala o
// worker novo e o cache antigo é descartado. O registro (static/js/app.js)
// limita o escopo a /app — o site e o /admin não passam por ele.
func handleServiceWorker(w http.ResponseWriter, _ *http.Request) {
	src, err := fs.ReadFile(web.StaticFS(), "js/sw.js")
	if err != nil {
		http.Error(w, "erro interno", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(strings.ReplaceAll(string(src), "__VERSION__", web.AssetVersion())))
}
