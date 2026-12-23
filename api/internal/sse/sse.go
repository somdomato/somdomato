// Package sse implementa um hub de Server-Sent Events simples: substitui o
// Socket.io do Next.js para atualizar "tocando agora", últimas/próximas e
// contagem de ouvintes sem reload — unidirecional (servidor→cliente), que é
// tudo que este caso de uso precisa.
package sse

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Event struct {
	Name string // usado como `event:` SSE — os templates fazem sse-swap por esse nome
	Data any    // string é enviada crua (ex.: HTML renderizado); qualquer outro tipo é serializado como JSON
}

type client struct {
	ch chan Event
	// dropped é fechado quando o cliente não acompanha o ritmo (canal
	// cheio): a conexão é encerrada para o EventSource reconectar e o
	// navegador ressincronizar o estado (ver htmx:sseOpen em player.js).
	dropped chan struct{}
	once    sync.Once
}

// clientBuffer comporta rajadas de troca de faixa das cinco rádios
// (song-changed + history + queue + capa por gênero) num cliente lento.
const clientBuffer = 64

type Hub struct {
	mu      sync.Mutex
	clients map[*client]bool
}

func NewHub() *Hub {
	return &Hub{clients: make(map[*client]bool)}
}

// Broadcast envia o evento para todos os clientes conectados. Não bloqueia:
// um cliente lento (canal cheio) é desconectado em vez de travar o hub —
// perder um evento em silêncio deixava o player mostrando a música errada
// até a troca seguinte; desconectado, ele reconecta e ressincroniza.
func (h *Hub) Broadcast(evt Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.ch <- evt:
		default:
			c.once.Do(func() { close(c.dropped) })
		}
	}
}

// Len é o número de clientes conectados.
func (h *Hub) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// ServeHTTP mantém a conexão SSE aberta e repassa eventos do hub.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.Serve(w, r, nil) }

// keepAlive: um comentário periódico impede que proxies (Nginx, Cloudflare)
// fechem uma conexão sem eventos.
const keepAlive = 25 * time.Second

// Serve é o ServeHTTP com um estado inicial opcional, montado depois que o
// cliente já está inscrito — nada que mude nesse meio-tempo se perde.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, initial func() []Event) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming não suportado", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // evita buffering no Nginx

	c := &client{ch: make(chan Event, clientBuffer), dropped: make(chan struct{})}
	h.mu.Lock()
	h.clients[c] = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		close(c.ch)
	}()

	if initial != nil {
		for _, evt := range initial() {
			writeEvent(w, evt)
		}
	}
	flusher.Flush() // abre a conexão no navegador mesmo sem eventos

	ping := time.NewTicker(keepAlive)
	defer ping.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.dropped:
			return
		case evt := <-c.ch:
			writeEvent(w, evt)
			flusher.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func writeEvent(w io.Writer, evt Event) {
	payload, ok := evt.Data.(string)
	if !ok {
		b, err := json.Marshal(evt.Data)
		if err != nil {
			return
		}
		payload = string(b)
	}
	fmt.Fprintf(w, "event: %s\n", evt.Name)
	for line := range strings.SplitSeq(payload, "\n") {
		fmt.Fprintf(w, "data: %s\n", line)
	}
	fmt.Fprint(w, "\n")
}
