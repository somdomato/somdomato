// Package httpserver monta o roteador HTTP: páginas públicas HTMX, painel
// admin, endpoints internos consumidos pelo Liquidsoap e o stream SSE.
package httpserver

import (
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/access"
	"github.com/somdomato/somdomato/api/internal/analytics"
	"github.com/somdomato/somdomato/api/internal/artistcover"
	"github.com/somdomato/somdomato/api/internal/audiofile"
	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/internal/autodownload"
	"github.com/somdomato/somdomato/api/internal/banners"
	"github.com/somdomato/somdomato/api/internal/deezerdl"
	"github.com/somdomato/somdomato/api/internal/ergo"
	"github.com/somdomato/somdomato/api/internal/groqeval"
	"github.com/somdomato/somdomato/api/internal/jingles"
	"github.com/somdomato/somdomato/api/internal/listeners"
	"github.com/somdomato/somdomato/api/internal/lyrics"
	"github.com/somdomato/somdomato/api/internal/members"
	"github.com/somdomato/somdomato/api/internal/musicinfo"
	"github.com/somdomato/somdomato/api/internal/protections"
	"github.com/somdomato/somdomato/api/internal/queue"
	"github.com/somdomato/somdomato/api/internal/requests"
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/internal/songs"
	"github.com/somdomato/somdomato/api/internal/sse"
	"github.com/somdomato/somdomato/api/internal/uploads"
	"github.com/somdomato/somdomato/web"
	"github.com/somdomato/somdomato/web/templates"
	"github.com/somdomato/somdomato/web/templates/pages"
)

// App agrega todas as dependências dos handlers — injetadas uma vez em
// main, sem globals.
type App struct {
	Cfg *config.Config
	Log *slog.Logger

	Pool        *pgxpool.Pool
	Queue       *queue.Store
	Protections *protections.Store
	Jingles     *jingles.Store
	Songs       *songs.Store
	Requests    *requests.Store
	Auth        *auth.Store
	Hub         *sse.Hub
	StatsHub    *sse.Hub // só administradores, ver stats_live.go
	SongsHub    *sse.Hub // só administradores, ver songs_live.go
	Uploads     *uploads.Store
	GroqEval    *groqeval.Evaluator
	Analytics   *analytics.Store

	// Access registra os acessos (IP, agente, região) e aplica os bans.
	Access *access.Service

	// ArtistCovers guarda o estado (leitura direta pelos handlers);
	// ArtistCoverResolver é quem sabe buscar/converter/persistir uma capa
	// nova — chamado fire-and-forget de handleMusicStarted. Ver
	// api/internal/artistcover para o fluxo completo.
	ArtistCovers        *artistcover.Store
	ArtistCoverResolver *artistcover.Resolver

	// Deezer é nil quando DEEZER_ARL não está configurado — /enviar/baixar
	// responde 503 nesse caso em vez de o processo inteiro falhar ao subir.
	Deezer *deezerdl.Client

	// Transcoder normaliza os arquivos enviados em /admin/envios. nil sem
	// ffmpeg: o envio de arquivo responde com erro, o resto funciona.
	Transcoder *audiofile.Transcoder

	// Settings guarda ajustes editáveis pelo painel (ex.: download
	// automático, ver internal/autodownload).
	Settings *settings.Store

	// AutoDownload é o worker de download automático; o painel de
	// /admin/envios lê dele o resultado da última rodada. Pode ser nil.
	AutoDownload *autodownload.Worker

	// Banners são as imagens do slider da home (ver /admin/pagina-inicial).
	Banners *banners.Store

	// MusicInfo traz os links externos verificados e as notícias das
	// páginas de artista e de música (ver internal/musicinfo).
	MusicInfo *musicinfo.Service

	// Lyrics lê as letras das músicas — preparação, ainda não há como
	// gravá-las (ver internal/lyrics).
	Lyrics *lyrics.Store

	// Listeners guarda os ouvintes de cada rádio e os recordes de
	// audiência mostrados no player (alimentado pelo polling do Icecast).
	Listeners *listeners.Tracker

	// Ergo é o servidor do chat, dono das contas dos ouvintes; Members guarda
	// os avatares. Ergo nil = contas desligadas (ver conta.go).
	Ergo    *ergo.Client
	Members *members.Store

	// AvatarHub avisa os webchats das trocas de avatar (ver conta.go).
	AvatarHub *sse.Hub

	// toastCfg é o cache da configuração dos avisos (ver toast.go).
	toastCfg atomic.Pointer[settings.Toast]

	// ornamentsCfg é o cache da configuração dos adereços (ver ornaments.go).
	ornamentsCfg atomic.Pointer[settings.Ornaments]
}

func NewRouter(app *App) http.Handler {
	mux := http.NewServeMux()

	if app.Analytics != nil {
		templates.SetTotalClicksSource(app.Analytics.TotalClicks)
	}
	templates.SetToastConfigSource(app.toastConfigJSON)
	templates.SetLogoOrnamentSource(func() templates.LogoOrnament { return app.logoOrnament(time.Now()) })

	registerInternalRadioRoutes(mux, app)
	registerFileRoutes(mux, app)
	registerOGImageRoutes(mux, app)
	registerSSERoutes(mux, app)
	registerPublicRoutes(mux, app)
	registerPWARoutes(mux, app)
	registerMusicInfoRoutes(mux, app)
	registerEnviarRoutes(mux, app)
	registerAdminRoutes(mux, app)
	registerOrnamentRoutes(mux, app)
	registerAnalyticsRoutes(mux, app)
	registerAccessRoutes(mux, app)
	registerContaRoutes(mux, app)

	fileServer := http.FileServer(http.FS(web.StaticFS()))
	mux.Handle("GET /static/", http.StripPrefix("/static/", fileServer))

	var handler http.Handler = withNotFoundPage(mux)
	handler = withSiteBans(app, handler)
	handler = withSecurityHeaders(handler)
	handler = withLogging(app.Log, handler)
	handler = withRecover(app.Log, handler)
	return handler
}

// withNotFoundPage troca a resposta "404 page not found" em texto puro do
// ServeMux pela página de erro do site — mux.Handler consulta o roteador
// sem executá-lo, então dá para detectar a ausência de rota (pattern vazio)
// antes de decidir entre a rota real e a página 404.
func withNotFoundPage(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern == "" {
			setHTMLHeaders(w)
			w.WriteHeader(http.StatusNotFound)
			_ = pages.NotFound().Render(r.Context(), w)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
