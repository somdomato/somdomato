// Package settings lê e grava a tabela chave/valor `settings`, usada para
// ajustes que o admin muda pelo painel sem redeploy.
package settings

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	KeyAutoDownloadEnabled  = "autodownload_enabled"
	KeyAutoDownloadCooldown = "autodownload_cooldown_hours"
	KeyAutoDownloadInterval = "autodownload_interval_hours"
)

// Limites do cooldown (pausa após um envio de usuário) e do intervalo entre
// downloads automáticos, em horas. Os mesmos limites valem para os dois.
const (
	DefaultAutoDownloadCooldownHours = 8
	DefaultAutoDownloadIntervalHours = 8
	MinAutoDownloadCooldownHours     = 1
	MaxAutoDownloadCooldownHours     = 24 * 7
)

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// get devolve ok=false quando a chave não existe.
func (s *Store) get(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("lendo setting %s: %w", key, err)
	}
	return v, true, nil
}

func (s *Store) set(ctx context.Context, key, value string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, key, value)
	if err != nil {
		return fmt.Errorf("gravando setting %s: %w", key, err)
	}
	return nil
}

// AutoDownload é a configuração do download automático de músicas.
type AutoDownload struct {
	Enabled bool
	// CooldownHours: quantas horas sem nenhum envio de usuário são exigidas
	// antes de a rádio baixar algo sozinha.
	CooldownHours int
	// IntervalHours: intervalo mínimo entre dois downloads automáticos.
	IntervalHours int
}

func (a AutoDownload) Cooldown() time.Duration {
	return time.Duration(a.CooldownHours) * time.Hour
}

func (a AutoDownload) Interval() time.Duration {
	return time.Duration(a.IntervalHours) * time.Hour
}

// GetAutoDownload lê a configuração; valores ausentes ou inválidos caem no
// padrão (ligado, cooldown 8h, intervalo 8h).
func (s *Store) GetAutoDownload(ctx context.Context) (AutoDownload, error) {
	out := AutoDownload{
		Enabled:       true,
		CooldownHours: DefaultAutoDownloadCooldownHours,
		IntervalHours: DefaultAutoDownloadIntervalHours,
	}

	enabled, ok, err := s.get(ctx, KeyAutoDownloadEnabled)
	if err != nil {
		return out, err
	}
	if ok {
		if b, perr := strconv.ParseBool(enabled); perr == nil {
			out.Enabled = b
		}
	}

	hours, ok, err := s.get(ctx, KeyAutoDownloadCooldown)
	if err != nil {
		return out, err
	}
	if ok {
		if n, perr := strconv.Atoi(hours); perr == nil && validCooldown(n) {
			out.CooldownHours = n
		}
	}

	interval, ok, err := s.get(ctx, KeyAutoDownloadInterval)
	if err != nil {
		return out, err
	}
	if ok {
		if n, perr := strconv.Atoi(interval); perr == nil && validCooldown(n) {
			out.IntervalHours = n
		}
	}
	return out, nil
}

func validCooldown(h int) bool {
	return h >= MinAutoDownloadCooldownHours && h <= MaxAutoDownloadCooldownHours
}

func (s *Store) SetAutoDownload(ctx context.Context, a AutoDownload) error {
	if !validCooldown(a.CooldownHours) {
		return fmt.Errorf("cooldown deve estar entre %d e %d horas", MinAutoDownloadCooldownHours, MaxAutoDownloadCooldownHours)
	}
	if !validCooldown(a.IntervalHours) {
		return fmt.Errorf("intervalo deve estar entre %d e %d horas", MinAutoDownloadCooldownHours, MaxAutoDownloadCooldownHours)
	}
	if err := s.set(ctx, KeyAutoDownloadEnabled, strconv.FormatBool(a.Enabled)); err != nil {
		return err
	}
	if err := s.set(ctx, KeyAutoDownloadInterval, strconv.Itoa(a.IntervalHours)); err != nil {
		return err
	}
	return s.set(ctx, KeyAutoDownloadCooldown, strconv.Itoa(a.CooldownHours))
}

// Chaves dos blocos opcionais da home (ver /admin/pagina-inicial).
const (
	KeyBannersEnabled  = "banners_enabled"
	KeyBannersInterval = "banners_interval_seconds"
	KeyChatEnabled     = "chat_enabled"
	KeyChatClient      = "chat_client"
	// KeyChatOpenDefault: se o chat começa aberto para quem ainda não tem
	// estado salvo no navegador (localStorage, ver components.ChatEmbed).
	KeyChatOpenDefault = "chat_open_default"
)

// ChatClient identifica o webchat IRC embutido na home. Os três rodam em
// outra VPS (repositório somdomato/chat), cada um num subdomínio próprio, e
// todos já entram no #somdomato pela própria configuração: KiwiIRC
// (client.json), gamja (config.json, "autojoin") e The Lounge (config.js,
// defaults.join, com o tema thelounge-theme-somdomato conectando sozinho).
// Não passe o canal na URL: o gamja abre o diálogo "Join channel" com
// ?channels= e o The Lounge mostra a tela "Connect" com ?join=.
type ChatClient string

const (
	ChatKiwiIRC   ChatClient = "kiwiirc"
	ChatGamja     ChatClient = "gamja"
	ChatTheLounge ChatClient = "thelounge"

	DefaultChatClient = ChatKiwiIRC
)

// ChatClientInfo descreve uma opção de webchat para o painel e para o embed.
type ChatClientInfo struct {
	ID    ChatClient
	Label string
	Hint  string
	URL   string
}

// ChatClients lista os webchats disponíveis, na ordem exibida no painel.
var ChatClients = []ChatClientInfo{
	{ChatKiwiIRC, "KiwiIRC", "Visual moderno e colorido, com emojis e temas.", "https://irc.somdomato.com/"},
	{ChatGamja, "gamja", "Minimalista e leve, ótimo no celular.", "https://gamja.somdomato.com/"},
	{ChatTheLounge, "The Lounge", "Estilo app de mensagens, com prévia de links e imagens.", "https://lounge.somdomato.com/"},
}

// ChatClientByID devolve a opção correspondente; ok=false se desconhecida.
func ChatClientByID(id ChatClient) (ChatClientInfo, bool) {
	for _, c := range ChatClients {
		if c.ID == id {
			return c, true
		}
	}
	return ChatClientInfo{}, false
}

// URL do webchat escolhido (cai no padrão se o valor for inválido).
func (c ChatClient) URL() string {
	if info, ok := ChatClientByID(c); ok {
		return info.URL
	}
	info, _ := ChatClientByID(DefaultChatClient)
	return info.URL
}

// Tempo que cada banner fica na tela, em segundos.
const (
	DefaultBannerIntervalSeconds = 6
	MinBannerIntervalSeconds     = 3
	MaxBannerIntervalSeconds     = 30
)

// HomeDisplay liga/desliga os blocos opcionais da home.
type HomeDisplay struct {
	BannersEnabled        bool
	BannerIntervalSeconds int
	ChatEnabled           bool
	ChatClient            ChatClient
	// ChatOpenDefault: estado inicial do chat (aberto/fechado) para quem não
	// tem preferência salva em localStorage.
	ChatOpenDefault bool
}

// GetHomeDisplay lê a configuração; valores ausentes ou inválidos caem no
// padrão (tudo ligado, 6s por banner, KiwiIRC, chat começando fechado).
func (s *Store) GetHomeDisplay(ctx context.Context) (HomeDisplay, error) {
	out := HomeDisplay{BannersEnabled: true, BannerIntervalSeconds: DefaultBannerIntervalSeconds, ChatEnabled: true, ChatClient: DefaultChatClient}
	rows, err := s.pool.Query(ctx, `SELECT key, value FROM settings WHERE key = ANY($1)`,
		[]string{KeyBannersEnabled, KeyBannersInterval, KeyChatEnabled, KeyChatClient, KeyChatOpenDefault})
	if err != nil {
		return out, fmt.Errorf("lendo configuração da home: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return out, err
		}
		switch k {
		case KeyBannersEnabled:
			if b, perr := strconv.ParseBool(v); perr == nil {
				out.BannersEnabled = b
			}
		case KeyChatEnabled:
			if b, perr := strconv.ParseBool(v); perr == nil {
				out.ChatEnabled = b
			}
		case KeyChatOpenDefault:
			if b, perr := strconv.ParseBool(v); perr == nil {
				out.ChatOpenDefault = b
			}
		case KeyChatClient:
			if _, ok := ChatClientByID(ChatClient(v)); ok {
				out.ChatClient = ChatClient(v)
			}
		case KeyBannersInterval:
			if n, perr := strconv.Atoi(v); perr == nil && validBannerInterval(n) {
				out.BannerIntervalSeconds = n
			}
		}
	}
	return out, rows.Err()
}

func validBannerInterval(n int) bool {
	return n >= MinBannerIntervalSeconds && n <= MaxBannerIntervalSeconds
}

func (s *Store) SetHomeDisplay(ctx context.Context, h HomeDisplay) error {
	if !validBannerInterval(h.BannerIntervalSeconds) {
		return fmt.Errorf("tempo por banner deve estar entre %d e %d segundos", MinBannerIntervalSeconds, MaxBannerIntervalSeconds)
	}
	if _, ok := ChatClientByID(h.ChatClient); !ok {
		return fmt.Errorf("estilo de chat desconhecido: %q", h.ChatClient)
	}
	if err := s.set(ctx, KeyBannersEnabled, strconv.FormatBool(h.BannersEnabled)); err != nil {
		return err
	}
	if err := s.set(ctx, KeyChatEnabled, strconv.FormatBool(h.ChatEnabled)); err != nil {
		return err
	}
	if err := s.set(ctx, KeyChatClient, string(h.ChatClient)); err != nil {
		return err
	}
	if err := s.set(ctx, KeyChatOpenDefault, strconv.FormatBool(h.ChatOpenDefault)); err != nil {
		return err
	}
	return s.set(ctx, KeyBannersInterval, strconv.Itoa(h.BannerIntervalSeconds))
}

// KeyGenreExclusivePct guarda o percentual do catálogo total a partir do qual
// uma rádio temática (gaúcha, modão, arrocha, romântico) passa a tocar
// SOMENTE músicas do próprio gênero (ver queue.pickAutoDJCandidates).
const KeyGenreExclusivePct = "genre_exclusive_threshold_pct"

const (
	DefaultGenreExclusivePct = 2.0
	MinGenreExclusivePct     = 0.0
	MaxGenreExclusivePct     = 100.0
)

func validGenreExclusivePct(p float64) bool {
	return p >= MinGenreExclusivePct && p <= MaxGenreExclusivePct
}

// GetGenreExclusivePct lê o percentual; ausente ou inválido cai no padrão (2%).
func (s *Store) GetGenreExclusivePct(ctx context.Context) (float64, error) {
	v, ok, err := s.get(ctx, KeyGenreExclusivePct)
	if err != nil || !ok {
		return DefaultGenreExclusivePct, err
	}
	p, perr := strconv.ParseFloat(v, 64)
	if perr != nil || !validGenreExclusivePct(p) {
		return DefaultGenreExclusivePct, nil
	}
	return p, nil
}

func (s *Store) SetGenreExclusivePct(ctx context.Context, p float64) error {
	if !validGenreExclusivePct(p) {
		return fmt.Errorf("percentual deve estar entre %g e %g", MinGenreExclusivePct, MaxGenreExclusivePct)
	}
	return s.set(ctx, KeyGenreExclusivePct, strconv.FormatFloat(p, 'f', -1, 64))
}
