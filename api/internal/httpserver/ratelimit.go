package httpserver

import (
	"net/http"
	"sync"
	"time"
)

// ipRateLimiter é um limitador simples de janela fixa por IP — usado só no
// endpoint público de pedidos para reforçar as proteções anti-repetição já
// existentes (evita flood de pedidos do mesmo IP).
type ipRateLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	limit  int
	window time.Duration
	swept  time.Time // última limpeza das chaves paradas
}

func newIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	return &ipRateLimiter{hits: make(map[string][]time.Time), limit: limit, window: window}
}

func (rl *ipRateLimiter) Allow(ip string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-rl.window)

	// Sem isto o mapa guardaria para sempre todo IP que já passou por aqui.
	if now.Sub(rl.swept) > rl.window {
		for k, hits := range rl.hits {
			if len(hits) == 0 || !hits[len(hits)-1].After(cutoff) {
				delete(rl.hits, k)
			}
		}
		rl.swept = now
	}

	var kept []time.Time
	for _, t := range rl.hits[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}

	if len(kept) >= rl.limit {
		rl.hits[ip] = kept
		return false
	}

	kept = append(kept, now)
	rl.hits[ip] = kept
	return true
}

// clientIP é o IP do cliente em texto. Vem de realIP, nunca do X-Forwarded-For:
// o primeiro item dele é escolhido pelo cliente, que assim trocaria de
// identidade a cada requisição (limites por IP e votos).
func clientIP(r *http.Request) string {
	return realIP(r).String()
}

// limitKey é a chave dos limites por IP. Em IPv6 vale o bloco /64, que é o que
// um assinante recebe: por endereço, bastaria trocar o final para escapar.
func limitKey(r *http.Request) string {
	ip := realIP(r)
	if ip.Is6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip.String()
}

func withRateLimit(rl *ipRateLimiter, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rl.Allow(limitKey(r)) {
			http.Error(w, "muitos pedidos — tente novamente em instantes", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}
