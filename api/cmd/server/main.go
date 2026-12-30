// cmd/server é o entrypoint HTTP: aplica migrations, monta as dependências
// e sobe o servidor.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/access"
	"github.com/somdomato/somdomato/api/internal/analytics"
	"github.com/somdomato/somdomato/api/internal/artistcover"
	"github.com/somdomato/somdomato/api/internal/audiofile"
	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/internal/autodownload"
	"github.com/somdomato/somdomato/api/internal/banners"
	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/internal/deezerdl"
	"github.com/somdomato/somdomato/api/internal/ergo"
	"github.com/somdomato/somdomato/api/internal/groqeval"
	"github.com/somdomato/somdomato/api/internal/httpserver"
	"github.com/somdomato/somdomato/api/internal/icecastclient"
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
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		log.Error("configuração inválida", "error", err)
		os.Exit(1)
	}

	if err := db.Migrate(cfg.DatabaseURL); err != nil {
		log.Error("aplicando migrations", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("conectando ao postgres", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	ensureSuperAdmin(ctx, cfg, auth.NewStore(pool), log)

	protectionsStore := protections.NewStore(pool)
	queueStore := queue.NewStore(pool, protectionsStore)
	hub := sse.NewHub()
	songsStore := songs.NewStore(pool)
	uploadsStore := uploads.NewStore(pool)
	analyticsStore := analytics.NewStore(pool)
	listenerTracker := listeners.NewTracker()
	settingsStore := settings.NewStore(pool)
	artistCoverStore := artistcover.NewStore(pool)
	artistCoverResolver := artistcover.NewResolver(cfg, artistCoverStore, songsStore.ListTitlesByArtist, log)

	var deezerClient *deezerdl.Client
	if cfg.DeezerARL != "" {
		deezerClient = deezerdl.New(cfg.DeezerARL, newOggTranscoder(cfg, log))
	} else {
		log.Warn("DEEZER_ARL não configurado — rota /enviar/baixar fica desativada")
	}

	// Independe de AUDIO_FORMAT: arquivos enviados pelo painel são sempre
	// normalizados para OGG.
	transcoder, err := audiofile.NewTranscoder()
	if err != nil {
		log.Warn("envio de arquivos em /admin/envios desativado", "error", err)
	}

	groqEvaluator := groqeval.New(cfg, pool, uploadsStore, songsStore, log)

	accessService := access.New(pool,
		access.NewGeo(cfg.GeoIPDBPath, cfg.MaxMindAccountID, cfg.MaxMindLicenseKey, log),
		cfg.IcecastBaseURL(), cfg.IcecastAdminPassword, log)
	accessService.ConfigurePush(access.PushConfig{
		BansFile: cfg.BansFile, StatusFile: cfg.BansStatusFile,
		CFToken: cfg.CloudflareWAFToken, CFZoneID: cfg.CloudflareZoneID, RadioHost: cfg.StreamHost(),
	})
	// Antes de aceitar conexões, para nenhum banido passar na subida.
	if err := accessService.ReloadBans(ctx); err != nil {
		log.Error("carregando banimentos", "error", err)
	}
	go accessService.Run(ctx)

	app := &httpserver.App{
		Cfg:                 cfg,
		Log:                 log,
		Pool:                pool,
		Queue:               queueStore,
		Protections:         protectionsStore,
		Jingles:             jingles.NewStore(pool),
		Songs:               songsStore,
		Requests:            requests.NewStore(pool, protectionsStore, queueStore),
		Auth:                auth.NewStore(pool),
		Hub:                 hub,
		StatsHub:            sse.NewHub(),
		SongsHub:            sse.NewHub(),
		AvatarHub:           sse.NewHub(),
		Uploads:             uploadsStore,
		GroqEval:            groqEvaluator,
		Analytics:           analyticsStore,
		Access:              accessService,
		ArtistCovers:        artistCoverStore,
		ArtistCoverResolver: artistCoverResolver,
		Deezer:              deezerClient,
		Transcoder:          transcoder,
		Settings:            settingsStore,
		AutoDownload:        autodownload.New(deezerClient, uploadsStore, songsStore, settingsStore, cfg.UploadsDir, log),
		Banners:             banners.NewStore(pool),
		MusicInfo:           musicinfo.New(pool, artistCoverResolver, log),
		Lyrics:              lyrics.NewStore(pool),
		Listeners:           listenerTracker,
		Ergo:                ergo.New(cfg.ErgoAPIURL, cfg.ErgoAPIToken, cfg.ChatJWTSecret),
		Members:             members.NewStore(pool),
	}
	if app.Ergo == nil {
		log.Warn("ERGO_API_URL/ERGO_API_TOKEN/CHAT_JWT_SECRET não configurados — contas de ouvintes desativadas")
	}

	// Recordes de audiência e total de cliques: uma consulta cada, só no
	// boot e em background — depois tudo é mantido em memória (ver
	// internal/listeners e analytics.Store.TotalClicks).
	go func() {
		if err := listenerTracker.LoadHistory(ctx, pool); err != nil {
			log.Error("carregando recordes de ouvintes", "error", err)
		}
		if err := analyticsStore.LoadTotalClicks(ctx); err != nil {
			log.Error("contando cliques totais", "error", err)
		}
	}()

	// Painel /admin/estatisticas em tempo real.
	go app.RunStatsLive(ctx)
	// Lista de /admin/musicas em tempo real.
	go app.RunSongsLive(ctx)

	// Avaliador Groq: chamadas espaçadas e com teto diário, ver internal/groqeval. Sem
	// GROQ_API_KEY o worker simplesmente não processa nada (uploads ficam
	// pendentes) — não impede o boot.
	go groqEvaluator.Run(ctx)

	// Download automático: baixa uma faixa sertaneja inédita quando ninguém
	// enviou nada durante o cooldown (ajustável em /admin/envios). Sem
	// DEEZER_ARL não faz nada.
	go app.AutoDownload.Run(ctx)

	// Alimenta o hub SSE com a contagem de ouvintes a cada 10s — mesma
	// cadência do polling que o front atual fazia em /api/listeners.
	go icecastclient.StartPolling(ctx, cfg.IcecastStatusURL, 10*time.Second, func(snap icecastclient.Snapshot) {
		hub.Broadcast(sse.Event{Name: "listeners-update", Data: listenerTracker.Update(snap)})
	})

	// Amostra os ouvintes por gênero a cada minuto para alimentar o
	// histórico do painel de estatísticas — cadência bem menor que o
	// polling de 10s do player (que só alimenta o "agora"), pra não inchar
	// stream_listener_samples.
	go icecastclient.StartPolling(ctx, cfg.IcecastStatusURL, time.Minute, func(snap icecastclient.Snapshot) {
		for _, m := range snap.Mountpoints {
			if err := analyticsStore.RecordListenerSample(ctx, m.Mountpoint, m.Listeners); err != nil {
				log.Error("gravando amostra de ouvintes", "error", err, "genre", m.Mountpoint)
			}
		}
	})

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpserver.NewRouter(app),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	go func() {
		log.Info("servidor iniciado", "addr", cfg.HTTPAddr, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("servidor encerrado com erro", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("encerrando servidor...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("erro no shutdown", "error", err)
	}
}

// newOggTranscoder devolve o conversor MP3→OGG usado pelos downloads de
// /enviar quando AUDIO_FORMAT=ogg (padrão). Retorna nil — downloads ficam
// em MP3 — quando AUDIO_FORMAT=mp3 ou quando o ffmpeg não está instalado;
// nesse segundo caso só loga um aviso, sem impedir o boot (mesmo padrão do
// cwebp em internal/artistcover).
func newOggTranscoder(cfg *config.Config, log *slog.Logger) *audiofile.Transcoder {
	if cfg.AudioFormat != audiofile.FormatOGG {
		log.Info("AUDIO_FORMAT=mp3 — downloads de /enviar ficam em MP3")
		return nil
	}
	t, err := audiofile.NewTranscoder()
	if err != nil {
		log.Warn("AUDIO_FORMAT=ogg mas ffmpeg não foi encontrado — downloads de /enviar ficam em MP3 (instale o pacote 'ffmpeg')", "error", err)
		return nil
	}
	return t
}

// ensureSuperAdmin garante que exista ao menos um super_admin, criando-o a
// partir de SUPER_ADMIN_* quando a tabela não tiver nenhum. Falha aqui não
// derruba o boot: o resto da rádio funciona sem painel.
func ensureSuperAdmin(ctx context.Context, cfg *config.Config, store *auth.Store, log *slog.Logger) {
	if cfg.SuperAdminEmail == "" || cfg.SuperAdminPassword == "" {
		log.Warn("SUPER_ADMIN_EMAIL/SUPER_ADMIN_PASSWORD não configurados — super admin inicial não será criado")
		return
	}
	created, err := store.EnsureSuperAdmin(ctx, cfg.SuperAdminName, cfg.SuperAdminEmail, cfg.SuperAdminPassword)
	if err != nil {
		log.Error("garantindo super admin inicial", "error", err)
		return
	}
	if created {
		log.Info("super admin inicial criado", "email", cfg.SuperAdminEmail)
	}
}
