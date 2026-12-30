// Package config centraliza toda a configuração da aplicação, lida do
// ambiente uma única vez na inicialização.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/somdomato/somdomato/api/internal/audiofile"
)

// Genre é um mountpoint/stream da rádio. Mantido como tipo fechado (não
// enum do banco) porque a lista de gêneros é uma decisão de produto, não de
// dado — igual a `GENRES` em src/config.ts.
type Genre string

const (
	GenreGeral         Genre = "geral"
	GenreGaucha        Genre = "gaucha"
	GenreModao         Genre = "modao"
	GenreArrocha       Genre = "arrocha"
	GenreRomantico     Genre = "romantico"
	DefaultGenre       Genre = GenreGeral
	QueueSize                = 10
	LastSongsLimit           = 20 // janela de histórico usada nas proteções anti-repetição
	RecentArtistsLimit       = 10
)

// AllGenres na ordem de exibição.
var AllGenres = []Genre{GenreGeral, GenreGaucha, GenreModao, GenreArrocha, GenreRomantico}

var genreLabels = map[Genre]string{
	GenreGeral:     "Geral",
	GenreGaucha:    "Gaúcha",
	GenreModao:     "Modão",
	GenreArrocha:   "Arrocha",
	GenreRomantico: "Romântico",
}

func (g Genre) Label() string {
	if l, ok := genreLabels[g]; ok {
		return l
	}
	return string(g)
}

// RadioName é o nome de exibição da rádio para este gênero. A stream
// "geral" é a rádio principal e não leva sufixo — só as demais mostram
// "Som do Mato · <Label>".
func (g Genre) RadioName() string {
	if g == GenreGeral {
		return "Som do Mato"
	}
	return "Som do Mato · " + g.Label()
}

func IsValidGenre(g string) bool {
	for _, v := range AllGenres {
		if string(v) == g {
			return true
		}
	}
	return false
}

// RotationType controla a probabilidade de uma música ser sorteada pelo
// AutoDJ. Pesos idênticos aos de src/lib/rotation.ts.
type RotationType string

const (
	RotationInativo     RotationType = "inativo"
	RotationUltraleve   RotationType = "ultraleve"
	RotationLeve        RotationType = "leve"
	RotationNormal      RotationType = "normal"
	RotationPesado      RotationType = "pesado"
	RotationUltrapesada RotationType = "ultrapesada"
)

var RotationWeights = map[RotationType]int{
	RotationInativo:     0,
	RotationUltraleve:   1,
	RotationLeve:        2,
	RotationNormal:      4,
	RotationPesado:      6,
	RotationUltrapesada: 8,
}

// RotationTiers é RotationWeights em ordem crescente de peso, excluindo
// "inativo" (essa é uma desativação manual do admin — votos nunca ativam
// nem desativam uma música automaticamente). Usada pelo ajuste de rotação
// por curtidas/descurtidas (ver internal/rotation.ApplyVoteShift).
var RotationTiers = []RotationType{
	RotationUltraleve,
	RotationLeve,
	RotationNormal,
	RotationPesado,
	RotationUltrapesada,
}

// VoteRotationThreshold é o número de curtidas (ou descurtidas) líquidas
// necessário para deslocar uma música um degrau de RotationTiers acima
// (ou abaixo).
const VoteRotationThreshold = 3

// VoteWeightStep é o multiplicador de peso no sorteio por voto líquido:
// cada curtida multiplica a chance da música por esse valor e cada
// descurtida divide (ver internal/rotation.VoteFactor). 1.25 = ±25% por voto.
const VoteWeightStep = 1.25

// VoteWeightMaxFactor limita o multiplicador acumulado por votos a
// [1/VoteWeightMaxFactor, VoteWeightMaxFactor].
const VoteWeightMaxFactor = 4.0

// TimeSlot é uma máscara de bits: 1=madrugada 2=manhã 4=tarde 8=noite, 15=todos.
type TimeSlot int

const (
	SlotMadrugada TimeSlot = 1
	SlotManha     TimeSlot = 2
	SlotTarde     TimeSlot = 4
	SlotNoite     TimeSlot = 8
	SlotTodos     TimeSlot = 15
)

// Config agrega todas as variáveis de ambiente da aplicação.
type Config struct {
	Env string // "development" | "production"

	// HTTP
	HTTPAddr string // ex: 127.0.0.1:3000 — nunca 0.0.0.0 em produção (Nginx faz TLS termination na frente)

	// Postgres
	DatabaseURL string

	// Diretórios de mídia
	MusicPath  string // raiz do catálogo de músicas (aceita .mp3 e .ogg)
	CoversDir  string // diretório gravável para capas extraídas/resolvidas
	JinglesDir string

	// Segurança
	JWTSecret          string
	InternalRadioToken string // header X-Internal-Token exigido pelas rotas /internal/*

	// Super admin inicial: criado no boot se não houver nenhum usuário com
	// papel super_admin (ver auth.Store.EnsureSuperAdmin). Vazios = não cria.
	SuperAdminName     string
	SuperAdminEmail    string
	SuperAdminPassword string

	// Icecast (para poll de ouvintes)
	IcecastStatusURL string

	// IcecastAdminPassword libera a lista de ouvintes (IP e agente) e a
	// derrubada de banidos (ver internal/access). Vazia = recurso desligado.
	IcecastAdminPassword string

	// GeoLite2-City: caminho da base e credenciais gratuitas da MaxMind para
	// baixá-la e mantê-la atualizada. Opcionais: sem a base, a região dos
	// acessos fica em branco.
	GeoIPDBPath       string
	MaxMindAccountID  string
	MaxMindLicenseKey string

	// Banimentos nas camadas da frente (ver internal/access/push.go).
	// Vazios = os bans valem só na API.
	BansFile           string // lista lida pelo serviço somdomato-bans
	BansStatusFile     string // resposta dele
	CloudflareWAFToken string
	CloudflareZoneID   string

	// Contas dos ouvintes, que são as contas do chat (ver internal/ergo).
	// Falta de qualquer uma desliga o recurso.
	ErgoAPIURL    string // raiz da API HTTP do Ergo, sem o /v1
	ErgoAPIToken  string
	ChatJWTSecret string // assina o token de login do webchat; igual ao do Ergo

	// LiquidsoapSkipURL é o endpoint HTTP do Liquidsoap (harbor) que pula a
	// faixa atual do AutoDJ de uma stream: POST <url>?genre=X.
	LiquidsoapSkipURL string

	// Rádio
	StreamBaseURL string // ex: https://radio.somdomato.com

	// NowPlayingDelay atrasa o broadcast SSE de "tocando agora" para
	// compensar o atraso entre o Liquidsoap iniciar a codificação da faixa
	// e o ouvinte de fato escutá-la (burst-on-connect do Icecast + buffer do
	// <audio> no navegador) — sem isso o card muda antes do som trocar.
	NowPlayingDelay time.Duration

	// Deezer/Groq (feature /enviar) — opcionais: sem eles as rotas ficam
	// desabilitadas, o resto da aplicação sobe normalmente.
	DeezerARL  string // cookie ARL de uma conta Deezer (idealmente premium, p/ mp3_320)
	UploadsDir string // onde os downloads pousam antes de entrar no catálogo
	GroqAPIKey string
	GroqModel  string

	// AudioFormat é o formato em que arquivos de áudio NOVOS são gravados
	// (downloads de /enviar): "ogg" (padrão, Ogg Vorbis via ffmpeg) ou
	// "mp3" (mantém o MP3 original do Deezer). Arquivos existentes nunca
	// são convertidos; a rádio toca os dois formatos. Ver internal/audiofile.
	AudioFormat audiofile.Format
}

func Load() (*Config, error) {
	cfg := &Config{
		Env:                  getEnv("APP_ENV", "development"),
		HTTPAddr:             getEnv("HTTP_ADDR", "127.0.0.1:3000"),
		DatabaseURL:          os.Getenv("DATABASE_URL"),
		MusicPath:            getEnv("MUSIC_PATH", "/var/music/sdm"),
		CoversDir:            getEnv("COVERS_DIR", "/var/music/sdm/covers"),
		JinglesDir:           getEnv("JINGLES_DIR", "/var/music/sdm/vinhetas"),
		JWTSecret:            os.Getenv("JWT_SECRET"),
		InternalRadioToken:   os.Getenv("RADIO_INTERNAL_TOKEN"),
		SuperAdminName:       getEnv("SUPER_ADMIN_NAME", "Super Admin"),
		SuperAdminEmail:      os.Getenv("SUPER_ADMIN_EMAIL"),
		SuperAdminPassword:   os.Getenv("SUPER_ADMIN_PASSWORD"),
		IcecastStatusURL:     getEnv("ICECAST_STATUS_URL", "http://localhost:8000/status-json.xsl"),
		IcecastAdminPassword: os.Getenv("ICECAST_ADMIN_PASSWORD"),
		GeoIPDBPath:          getEnv("GEOIP_DB_PATH", "tmp/GeoLite2-City.mmdb"),
		MaxMindAccountID:     os.Getenv("MAXMIND_ACCOUNT_ID"),
		MaxMindLicenseKey:    os.Getenv("MAXMIND_LICENSE_KEY"),
		BansFile:             os.Getenv("BANS_FILE"),
		BansStatusFile:       os.Getenv("BANS_STATUS_FILE"),
		CloudflareWAFToken:   os.Getenv("CLOUDFLARE_WAF_TOKEN"),
		CloudflareZoneID:     os.Getenv("CLOUDFLARE_ZONE_ID"),
		ErgoAPIURL:           os.Getenv("ERGO_API_URL"),
		ErgoAPIToken:         os.Getenv("ERGO_API_TOKEN"),
		ChatJWTSecret:        os.Getenv("CHAT_JWT_SECRET"),
		LiquidsoapSkipURL:    getEnv("LIQUIDSOAP_SKIP_URL", "http://127.0.0.1:8081/skip"),
		StreamBaseURL:        getEnv("STREAM_BASE_URL", "https://radio.somdomato.com"),
		DeezerARL:            os.Getenv("DEEZER_ARL"),
		UploadsDir:           getEnv("UPLOADS_DIR", getEnv("MUSIC_PATH", "/var/music/sdm")+"/uploads"),
		GroqAPIKey:           os.Getenv("GROQ_API_KEY"),
		GroqModel:            getEnv("GROQ_MODEL", "openai/gpt-oss-20b"),
		NowPlayingDelay:      time.Duration(getEnvInt("RADIO_NOWPLAYING_DELAY_SECONDS", 8)) * time.Second,
	}

	audioFormat, err := audiofile.ParseFormat(getEnv("AUDIO_FORMAT", string(audiofile.DefaultFormat)))
	if err != nil {
		return nil, fmt.Errorf("AUDIO_FORMAT: %w", err)
	}
	cfg.AudioFormat = audioFormat

	var missing []string
	if cfg.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	if cfg.JWTSecret == "" {
		missing = append(missing, "JWT_SECRET")
	}
	if cfg.InternalRadioToken == "" {
		missing = append(missing, "RADIO_INTERNAL_TOKEN")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("variáveis de ambiente obrigatórias ausentes: %s", strings.Join(missing, ", "))
	}

	// Os valores do .env.example são públicos: com eles qualquer um assinaria
	// uma sessão de admin.
	if cfg.IsProduction() {
		for name, v := range map[string]string{"JWT_SECRET": cfg.JWTSecret, "RADIO_INTERNAL_TOKEN": cfg.InternalRadioToken} {
			if strings.HasPrefix(v, "dev-change-me") {
				return nil, fmt.Errorf("%s ainda tem o valor de exemplo: gere um segredo (openssl rand -hex 32)", name)
			}
		}
	}

	return cfg, nil
}

func (c *Config) IsProduction() bool { return c.Env == "production" }

// IcecastBaseURL é a raiz do Icecast, derivada de IcecastStatusURL.
func (c *Config) IcecastBaseURL() string {
	u, err := url.Parse(c.IcecastStatusURL)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// StreamHost é o host público da stream, sem porta.
func (c *Config) StreamHost() string {
	u, err := url.Parse(c.StreamBaseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// StreamURL monta a URL pública do mountpoint Icecast para o gênero. A
// extensão .mp3 é intencional: versões do WebKit no iOS não reconhecem de
// forma confiável streams de áudio cujas URLs não têm extensão, mesmo quando
// o Content-Type é audio/mpeg. Nginx/Icecast a removem antes do mountpoint.
func (c *Config) StreamURL(genre Genre) string {
	return strings.TrimRight(c.StreamBaseURL, "/") + "/" + string(genre) + ".mp3"
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
