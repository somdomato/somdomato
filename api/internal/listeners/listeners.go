// Package listeners mantém em memória os ouvintes de cada rádio e os
// recordes (pico) de audiência — por rádio e somando todas — para o
// indicador do player. O "agora" vem do polling de 10s do Icecast; o pico é
// o maior entre o histórico de stream_listener_samples (lido uma única vez
// no boot), o listener_peak do Icecast e os valores vistos desde então.
//
// Ler o pico do banco a cada render/evento sairia caro: as agregações sobre
// stream_listener_samples custam 0,5–1s de CPU numa VPS de um núcleo
// dividida com o Liquidsoap (ver admin_stats.go).
package listeners

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/icecastclient"
)

// GenreCount é o "agora" e o recorde de uma rádio.
type GenreCount struct {
	Now  int `json:"now"`
	Peak int `json:"peak"`
}

// Snapshot é o payload do evento SSE "listeners-update" e o estado inicial
// renderizado no player.
type Snapshot struct {
	Genres    map[string]GenreCount `json:"genres"`
	Total     int                   `json:"total"`
	TotalPeak int                   `json:"totalPeak"`
}

// Genre devolve a contagem da rádio (zerada se desconhecida).
func (s Snapshot) Genre(g config.Genre) GenreCount {
	return s.Genres[string(g)]
}

type Tracker struct {
	mu        sync.RWMutex
	now       map[string]int
	peak      map[string]int
	total     int
	totalPeak int
}

func NewTracker() *Tracker {
	return &Tracker{now: map[string]int{}, peak: map[string]int{}}
}

// LoadHistory semeia os recordes com o histórico gravado. Feito uma vez, em
// background, no boot: até terminar, o pico mostrado é o visto ao vivo.
func (t *Tracker) LoadHistory(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx,
		`SELECT genre, MAX(listeners) FROM stream_listener_samples GROUP BY genre`)
	if err != nil {
		return err
	}
	perGenre := map[string]int{}
	for rows.Next() {
		var g string
		var n int
		if err := rows.Scan(&g, &n); err != nil {
			rows.Close()
			return err
		}
		perGenre[g] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// Soma das rádios por minuto — mesma regra do "Pico de ouvintes" do
	// painel de estatísticas (uma amostra por rádio por minuto).
	var total int
	if err := pool.QueryRow(ctx, `
		SELECT COALESCE(MAX(s), 0) FROM (
			SELECT SUM(listeners) AS s FROM stream_listener_samples
			GROUP BY date_trunc('minute', sampled_at)
		) m`).Scan(&total); err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	for g, n := range perGenre {
		t.peak[g] = max(t.peak[g], n)
	}
	t.totalPeak = max(t.totalPeak, total)
	return nil
}

// Update aplica uma leitura do Icecast e devolve o estado resultante.
func (t *Tracker) Update(snap icecastclient.Snapshot) Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.total = 0
	for _, m := range snap.Mountpoints {
		t.now[m.Mountpoint] = m.Listeners
		t.peak[m.Mountpoint] = max(t.peak[m.Mountpoint], m.Listeners, m.Peak)
		t.total += m.Listeners
	}
	// snap.TotalPeak (soma dos picos de cada mount) não é um pico
	// simultâneo de verdade — o recorde total só considera somas reais.
	t.totalPeak = max(t.totalPeak, t.total)
	return t.snapshotLocked()
}

// Current devolve o último estado conhecido.
func (t *Tracker) Current() Snapshot {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.snapshotLocked()
}

func (t *Tracker) snapshotLocked() Snapshot {
	s := Snapshot{Genres: make(map[string]GenreCount, len(config.AllGenres)), Total: t.total, TotalPeak: t.totalPeak}
	for _, g := range config.AllGenres {
		s.Genres[string(g)] = GenreCount{Now: t.now[string(g)], Peak: t.peak[string(g)]}
	}
	return s
}
