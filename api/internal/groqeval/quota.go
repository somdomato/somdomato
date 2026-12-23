package groqeval

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A chave da Groq é compartilhada com outros sistemas e o plano gratuito tem
// teto diário (a documentação já citou de 100 a 1000 requisições/dia para o
// modelo padrão). Os valores abaixo usam só uma fração do menor deles.
const (
	// minCallInterval é o espaço mínimo entre duas chamadas.
	minCallInterval = 5 * time.Minute
	// maxCallsPerDay limita as chamadas em qualquer janela de 24h.
	maxCallsPerDay = 40
	// reservePct: com menos que isso da cota diária da conta sobrando
	// (somando o uso dos outros sistemas), a rádio para e deixa o resto a eles.
	reservePct = 30
	// minPause é a pausa mínima após um 429 ou cota baixa; maxPause protege
	// contra um cabeçalho absurdo.
	minPause = time.Hour
	maxPause = 24 * time.Hour
)

// quota autoriza cada chamada à Groq. O estado fica no banco, então vale
// entre reinícios e entre instâncias.
type quota struct {
	pool *pgxpool.Pool
}

// reserve registra uma chamada e devolve true se ela pode ser feita agora.
// A chamada conta mesmo se falhar depois.
func (q quota) reserve(ctx context.Context) (bool, error) {
	tx, err := q.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("reservando chamada à Groq: %w", err)
	}
	defer tx.Rollback(ctx)

	// O lock serializa instâncias concorrentes até o commit.
	if _, err := tx.Exec(ctx, `LOCK TABLE groq_calls IN EXCLUSIVE MODE`); err != nil {
		return false, fmt.Errorf("reservando chamada à Groq: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM groq_calls WHERE called_at < now() - interval '2 days'`); err != nil {
		return false, fmt.Errorf("limpando chamadas antigas: %w", err)
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO groq_calls (called_at)
		SELECT now()
		WHERE NOT EXISTS (SELECT 1 FROM groq_pause WHERE paused_until > now())
		  AND NOT EXISTS (SELECT 1 FROM groq_calls WHERE called_at > now() - make_interval(secs => $1))
		  AND (SELECT count(*) FROM groq_calls WHERE called_at > now() - interval '24 hours') < $2`,
		minCallInterval.Seconds(), maxCallsPerDay)
	if err != nil {
		return false, fmt.Errorf("reservando chamada à Groq: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("reservando chamada à Groq: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (q quota) pause(ctx context.Context, d time.Duration) error {
	_, err := q.pool.Exec(ctx, `
		INSERT INTO groq_pause (paused_until) VALUES (now() + make_interval(secs => $1))
		ON CONFLICT (id) DO UPDATE SET paused_until = greatest(groq_pause.paused_until, excluded.paused_until)`, d.Seconds())
	if err != nil {
		return fmt.Errorf("pausando chamadas à Groq: %w", err)
	}
	return nil
}

// pauseFor lê a resposta da Groq e diz por quanto tempo parar (0 = seguir).
// Os cabeçalhos x-ratelimit-*-requests são da cota diária da conta inteira.
func pauseFor(status int, h http.Header) time.Duration {
	if status == http.StatusTooManyRequests {
		secs, _ := strconv.ParseFloat(h.Get("Retry-After"), 64)
		if !(secs > 0) {
			secs = 0
		}
		return clampPause(time.Duration(min(secs, maxPause.Seconds()) * float64(time.Second)))
	}
	limit, errL := strconv.Atoi(h.Get("X-Ratelimit-Limit-Requests"))
	remaining, errR := strconv.Atoi(h.Get("X-Ratelimit-Remaining-Requests"))
	if errL != nil || errR != nil || remaining*100 >= limit*reservePct {
		return 0
	}
	reset, _ := time.ParseDuration(h.Get("X-Ratelimit-Reset-Requests"))
	return clampPause(reset)
}

func clampPause(d time.Duration) time.Duration {
	return min(max(d, minPause), maxPause)
}
