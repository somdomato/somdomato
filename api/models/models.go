// Package models contém as structs de domínio compartilhadas entre pacotes.
package models

import "time"

type Song struct {
	ID               int64
	Title            string
	Artist           string
	Album            *string
	Path             string
	Cover            string
	TimeSlots        int
	Rotation         string
	Genre            string
	AllowedInGeneral bool
	RequestsCount    int
	LikesCount       int
	DislikesCount    int
	VoteShift        int
	// PlaysCount é quantas vezes a música já tocou (queue_entries com
	// status 'played') — só preenchido por consultas que pedem
	// explicitamente esse dado (ver
	// songs.Store.PlayCounts), fica zero nas demais.
	PlaysCount int
	// LastPlayedAt é o início da execução mais recente (inclusive a que está
	// no ar); nil se nunca tocou. Só preenchido na lista do admin (ver
	// songs.Store.LastPlayed).
	LastPlayedAt *time.Time
	CreatedAt    time.Time
}

// ArtistCard resume um artista para o grid de /artistas: nome, uma capa
// representativa e a contagem de músicas.
type ArtistCard struct {
	Name      string
	Cover     string
	SongCount int
}

type Request struct {
	ID        int64
	SongID    int64
	Genre     string
	Order     int
	CreatedAt time.Time
}

// QueueEntryStatus segue a máquina de estados documentada na migration:
// scheduled -> pending -> current -> played | skipped.
type QueueEntryStatus string

const (
	StatusScheduled QueueEntryStatus = "scheduled"
	StatusPending   QueueEntryStatus = "pending"
	StatusCurrent   QueueEntryStatus = "current"
	StatusPlayed    QueueEntryStatus = "played"
	StatusSkipped   QueueEntryStatus = "skipped"
)

type QueueSource string

const (
	SourceAutoDJ  QueueSource = "autodj"
	SourceRequest QueueSource = "request"
	SourceAdmin   QueueSource = "admin"
)

// QueueEntry é uma linha da timeline com os dados da música já resolvidos
// (join com songs) — o formato que os handlers HTTP/templates consomem.
type QueueEntry struct {
	QueueEntryID     int64
	SongID           int64
	Title            string
	Artist           string
	Path             string
	Cover            string
	Genre            string
	AllowedInGeneral bool
	Source           QueueSource
	RequestID        *int64
	RequestedAt      *time.Time
}

type ConfirmedCurrent struct {
	SongID           int64
	Title            string
	Artist           string
	Path             string
	Cover            string
	Genre            string
	AllowedInGeneral bool
	WasRequested     bool
	RequestedAt      *time.Time
}

// JingleKind distingue vinhetas da rádio de vinhetas comerciais — ambas
// vivem na tabela `jingles` e tocam entre músicas sem entrar na fila.
type JingleKind string

const (
	JingleKindJingle     JingleKind = "jingle"
	JingleKindCommercial JingleKind = "commercial"
)

type Jingle struct {
	ID       int64
	Title    string
	Filename string
	Path     string
	Duration *int
	Active   bool
	Kind     JingleKind
}

// UploadStatus é o ciclo de vida de uma faixa baixada via /enviar aguardando
// avaliação: pending -> evaluating -> approved|rejected.
type UploadStatus string

const (
	UploadPending    UploadStatus = "pending"
	UploadEvaluating UploadStatus = "evaluating"
	UploadApproved   UploadStatus = "approved"
	UploadRejected   UploadStatus = "rejected"
)

// Origem da categoria de um envio (uploads.genre_source).
const (
	GenreManual  = "manual"  // escolhida por uma pessoa; a IA não altera
	GenreCatalog = "catalog" // deduzida das músicas do artista na rádio
	GenreAI      = "ai"
	GenreDefault = "default"
)

type Upload struct {
	ID        int64
	Title     string
	Artist    string
	DeezerID  string
	Thumbnail *string
	Filename  string
	Path      string
	Duration  *int
	Status    UploadStatus
	// Genre é nil enquanto a categoria não foi decidida; GenreSource é uma
	// das constantes Genre* acima (nil em envios antigos).
	Genre       *string
	GenreSource *string
	AIReason    *string
	Attempts    int
	SongID      *int64
	RequestedIP string
	// Auto: baixado pelo download automático, não por um usuário.
	Auto      bool
	CreatedAt time.Time
}

// ManualGenre devolve a categoria escolhida por uma pessoa, ou "" se ela
// ficou no automático.
func (u Upload) ManualGenre() string {
	if u.Genre != nil && u.GenreSource != nil && *u.GenreSource == GenreManual {
		return *u.Genre
	}
	return ""
}

type User struct {
	ID           int64
	Name         string
	Email        string
	Account      string // conta do chat; a senha dela fica no Ergo
	PasswordHash string
	Role         string
	CreatedAt    time.Time
}
