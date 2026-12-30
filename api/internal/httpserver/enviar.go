// Rota pública /enviar: busca no Deezer e download (sem subprocess, ver
// internal/deezerdl) direto para a fila de avaliação por IA
// (internal/groqeval). Porta de src/app/enviar/page.tsx e
// src/app/api/deezer/{search,download}/route.ts do Next.js antigo.
package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a-h/templ"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/deezerdl"
	"github.com/somdomato/somdomato/api/internal/uploads"
	"github.com/somdomato/somdomato/web/templates/components"
	"github.com/somdomato/somdomato/web/templates/pages"
)

// enviarDownloadLimiter é deliberadamente mais apertado que o rate limit de
// pedidos (pedidos só grava uma linha; baixar consome banda, CPU e um slot
// da conta Deezer) — mesmo teto do sistema antigo.
var (
	// enviarSearchLimiter: com o debounce do cliente cada busca já
	// representa uma pausa na digitação; 30/min cobre quem refina o termo
	// algumas vezes e ainda clica em "carregar mais".
	enviarSearchLimiter   = newIPRateLimiter(30, time.Minute)
	enviarDownloadLimiter = newIPRateLimiter(5, time.Hour)
	// enviarDownloadGlobalLimiter protege a conta Deezer em si (não um IP
	// específico): admins pulam o limite por IP acima (útil ao testar o
	// site), mas continuam contando aqui, junto com todo mundo — assim a
	// soma de downloads de admin + usuários públicos não pode ultrapassar o
	// teto que a conta Deezer tolera, mesmo que nenhum IP individual estoure.
	enviarDownloadGlobalLimiter = newIPRateLimiter(45, time.Hour)
)

// enviarDownloadGlobalKey é a única chave usada em enviarDownloadGlobalLimiter
// — ipRateLimiter é genérico por string, então reaproveitamos a mesma
// estrutura para um contador global em vez de um por IP.
const enviarDownloadGlobalKey = "global"

func registerEnviarRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /enviar", handleEnviar(app))
	mux.HandleFunc("GET /enviar/modal", handleEnviarModal(app))
	mux.HandleFunc("GET /enviar/buscar", handleEnviarBuscar(app))
	mux.HandleFunc("POST /enviar/baixar", requireCSRF(handleEnviarBaixar(app)))
	mux.HandleFunc("GET /enviar/progresso/{jobId}", handleEnviarProgresso(app))
}

func handleEnviar(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trackPageView(app, w, r, r.URL.Path)
		token := ensureCSRFCookie(w, r)
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		render(w, pages.Enviar(pages.EnviarData{
			Player: buildPlayerData(r.Context(), app, config.DefaultGenre), CSRFToken: token, IsAdmin: isAdminRequest(app, r), Query: query,
		}))
	}
}

// handleEnviarModal devolve só o painel de envio (sem layout) para o modal
// aberto pelo menu — rota paralela a GET /enviar, inclusive o "?q=" que
// já dispara a busca ao carregar.
func handleEnviarModal(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if redirectNonHTMXModal(w, r, "/enviar") {
			return
		}
		trackPageView(app, w, r, "/enviar")
		token := ensureCSRFCookie(w, r)
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		render(w, components.EnviarPanel(components.EnviarPanelData{
			IDPrefix: "enviar-modal", CSRFToken: token, Query: query,
		}))
	}
}

// searchCacheTTL absorve buscas repetidas (usuário digitando, aba
// recarregando) sem golpear a API pública do Deezer a cada tecla — o
// hx-trigger já debounça no cliente (e aborta a busca anterior via
// hx-sync), e deezerdl.publicAPIThrottle espaça as chamadas que sobram.
const searchCacheTTL = 60 * time.Second

// maxSearchCacheEntries: acima disso o cache inteiro é descartado em vez de
// crescer sem limite — um mapa simples é suficiente para o volume esperado
// (buscas de rádio, não um motor de busca geral), então não vale a
// complexidade de um LRU de verdade.
const maxSearchCacheEntries = 2000

// searchPageSize é o mínimo de resultados por página — tanto na primeira
// busca quanto em cada "carregar mais". A página bruta em que ele é
// atingido é consumida inteira (pode passar um pouco do mínimo), porque só
// o "next" do Deezer diz com exatidão onde a próxima começa.
const searchPageSize = 20

// rawSearchPageSize e maxRawSearchPages: o filtro de gênero (e a remoção de
// faixas indisponíveis na região, que o Deezer faz depois de paginar)
// descarta parte dos resultados, então cada página é completada buscando
// mais resultados brutos — até esse teto, para não estourar a cota do
// Deezer numa única requisição.
const (
	rawSearchPageSize = 25
	maxRawSearchPages = 8
)

type searchCacheEntry struct {
	results    []deezerdl.SearchResult
	nextOffset int
	hasMore    bool
	expires    time.Time
}

var (
	searchCacheMu sync.Mutex
	searchCache   = map[string]searchCacheEntry{}
)

func handleEnviarBuscar(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := clipText(r.URL.Query().Get("q"))
		offset := parseNonNegativeInt(r.URL.Query().Get("offset"))
		token := csrfTokenFromRequest(r)

		if len(query) < 2 {
			return
		}

		// Checado aqui (e não via withRateLimit) pelo mesmo motivo de
		// handleEnviarBaixar: um 429 puro não é trocado pelo htmx e a lista
		// ficava parada, parecendo que a busca não existia.
		if !enviarSearchLimiter.Allow(limitKey(r)) {
			_ = components.EnviarSearchError(query, offset).Render(r.Context(), w)
			return
		}

		results, nextOffset, hasMore, err := searchDeezerCached(r.Context(), query, offset)
		if err != nil {
			// Busca abortada pelo cliente (hx-sync substituiu por uma mais
			// nova): ninguém vai ler a resposta, e não é falha do Deezer.
			if r.Context().Err() != nil {
				return
			}
			app.Log.Error("buscando no deezer", "error", err)
			_ = components.EnviarSearchError(query, offset).Render(r.Context(), w)
			return
		}

		if len(results) == 0 && offset == 0 && !hasMore {
			_ = components.EnviarNoResults(query).Render(r.Context(), w)
			return
		}

		// Só leitura do acervo: sugerir a categoria nunca chama a IA.
		artists := make([]string, len(results))
		for i, res := range results {
			artists[i] = res.Artist
		}
		genres, err := app.Uploads.GenresByArtist(r.Context(), artists...)
		if err != nil {
			app.Log.Warn("sugerindo categorias na busca", "error", err)
		}

		for _, res := range results {
			item := components.EnviarSearchItem{
				ID: res.ID, Title: res.Title, Artist: res.Artist, Thumbnail: res.Thumbnail, Duration: res.Duration,
				SuggestedGenre: genres[res.Artist].Top(),
			}
			_ = components.EnviarResultRow(item, token).Render(r.Context(), w)
		}

		if hasMore {
			_ = components.EnviarLoadMore(query, nextOffset).Render(r.Context(), w)
		}
	}
}

func parseNonNegativeInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// clipText corta textos vindos do formulário público, que são gravados e
// exibidos no painel.
func clipText(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return s
}

// deezerImageURL devolve a miniatura só se ela for mesmo do Deezer. O campo vem
// do formulário público e vira a capa da música: qualquer outro endereço faria
// o navegador do admin e dos ouvintes acessar um servidor de terceiros.
func deezerImageURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || len(raw) > 500 {
		return ""
	}
	host := u.Hostname()
	if host == "api.deezer.com" || strings.HasSuffix(host, ".dzcdn.net") {
		return raw
	}
	return ""
}

// searchDeezerCached devolve uma página de resultados sertanejos. offset é
// o índice na busca bruta do Deezer (não na lista filtrada); nextOffset é
// de onde a próxima página continua e hasMore indica se vale oferecer
// "carregar mais".
func searchDeezerCached(ctx context.Context, query string, offset int) (results []deezerdl.SearchResult, nextOffset int, hasMore bool, err error) {
	cacheKey := fmt.Sprintf("%s|%d", query, offset)

	searchCacheMu.Lock()
	if entry, ok := searchCache[cacheKey]; ok && time.Now().Before(entry.expires) {
		searchCacheMu.Unlock()
		return entry.results, entry.nextOffset, entry.hasMore, nil
	}
	searchCacheMu.Unlock()

	results, nextOffset, hasMore, err = searchSertanejo(ctx, query, offset)
	if err != nil {
		return nil, 0, false, err
	}
	// Cancelado no meio do filtro de gênero: FilterSertanejo é fail-open,
	// então o resultado pode trazer faixas que não deveriam passar — não
	// cacheia (nem devolve) um resultado incompleto.
	if err := ctx.Err(); err != nil {
		return nil, 0, false, err
	}

	searchCacheMu.Lock()
	if len(searchCache) >= maxSearchCacheEntries {
		searchCache = map[string]searchCacheEntry{}
	}
	searchCache[cacheKey] = searchCacheEntry{
		results: results, nextOffset: nextOffset, hasMore: hasMore,
		expires: time.Now().Add(searchCacheTTL),
	}
	searchCacheMu.Unlock()

	return results, nextOffset, hasMore, nil
}

// searchSertanejo busca no Deezer e mantém só faixas de álbuns Sertanejo,
// consumindo páginas brutas até juntar searchPageSize resultados. offset e
// o nextOffset devolvido são posições na busca bruta do Deezer.
func searchSertanejo(ctx context.Context, query string, offset int) ([]deezerdl.SearchResult, int, bool, error) {
	results := make([]deezerdl.SearchResult, 0, searchPageSize)
	seen := map[string]struct{}{}
	idx := offset

	for page := 0; page < maxRawSearchPages; page++ {
		raw, err := deezerdl.Search(ctx, query, rawSearchPageSize, idx)
		if err != nil {
			// Já temos resultados de páginas anteriores: melhor mostrá-los e
			// deixar o "carregar mais" tentar de novo a partir daqui.
			if len(results) > 0 {
				return results, idx, true, nil
			}
			return nil, 0, false, err
		}

		kept := deezerdl.FilterSertanejo(ctx, raw.Results)
		keptIDs := make(map[string]struct{}, len(kept))
		for _, k := range kept {
			keptIDs[k.ID] = struct{}{}
		}

		for _, res := range raw.Results {
			if _, ok := keptIDs[res.ID]; !ok {
				continue
			}
			// Mesma faixa em vários álbuns/coletâneas aparece repetida na
			// busca; mostra só a primeira.
			key := dedupeKey(res)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}

			results = append(results, res)
		}

		if !raw.HasMore || len(results) >= searchPageSize {
			return results, raw.NextIndex, raw.HasMore, nil
		}
		idx = raw.NextIndex
	}
	return results, idx, true, nil
}

// dedupeKey identifica a "mesma música" (mesmo título e artista, ignorando
// caixa e espaços) para esconder duplicatas de coletâneas/relançamentos.
func dedupeKey(r deezerdl.SearchResult) string {
	return strings.ToLower(strings.Join(strings.Fields(r.Artist+" "+r.Title), " "))
}

// --- Download em background com progresso via SSE ---------------------------

// maxActiveJobs limita quantos downloads podem estar "em voo" (da criação
// do job até a limpeza pós-conclusão) ao mesmo tempo, contando também os
// que estão enfileirados esperando um slot do semáforo do deezerdl. É uma
// segunda linha de defesa além do rate limit por IP: protege contra muitos
// IPs distintos pedindo ao mesmo tempo, não só um IP abusando.
const maxActiveJobs = 200

var activeJobs atomic.Int64

type downloadJob struct {
	mu      sync.Mutex
	history []string // fragmentos HTML já emitidos, para replay em reconexões do EventSource
	subs    map[chan string]struct{}
	closed  bool
}

func newDownloadJob() *downloadJob {
	return &downloadJob{subs: make(map[chan string]struct{})}
}

func (j *downloadJob) publish(html string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return
	}
	j.history = append(j.history, html)
	for ch := range j.subs {
		select {
		case ch <- html:
		default: // assinante lento perde o intermediário; o final ainda chega via close+replay
		}
	}
}

func (j *downloadJob) finish() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.closed = true
	for ch := range j.subs {
		close(ch)
	}
	j.subs = nil
}

func (j *downloadJob) subscribe() (chan string, []string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	history := append([]string(nil), j.history...)
	if j.closed {
		return nil, history, true
	}
	ch := make(chan string, 8)
	j.subs[ch] = struct{}{}
	return ch, history, false
}

func (j *downloadJob) unsubscribe(ch chan string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.subs, ch)
}

var downloadJobs sync.Map // jobID string -> *downloadJob

func newJobID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func handleEnviarBaixar(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trackID := r.FormValue("track_id")
		title := clipText(r.FormValue("title"))
		artist := clipText(r.FormValue("artist"))
		thumbnail := deezerImageURL(r.FormValue("thumbnail"))
		genre := r.FormValue("genre") // vazio = automática

		if trackID == "" || title == "" || artist == "" {
			http.Error(w, "dados inválidos", http.StatusBadRequest)
			return
		}
		// Checado aqui (em vez de em middleware, como enviarSearchLimiter) para
		// poder renderizar EnviarBaixarError — um 429 puro de middleware chega
		// antes do handler e o htmx não troca o conteúdo do alvo em respostas
		// não-2xx por padrão, então o usuário não via mensagem nenhuma.
		isAdmin := isAdminRequest(app, r)
		reject := func(message string) {
			respondToast(w, r, app, toastPayload{
				Kind: "error", Event: toastEventSend, Title: "Envio não iniciado",
				Message: title + " — " + message, Cover: thumbnail,
			}, false)
			render(w, components.EnviarBaixarError(trackID, title, artist, message))
		}
		if !isAdmin && !enviarDownloadLimiter.Allow(limitKey(r)) {
			reject("limite de downloads atingido — tente novamente mais tarde")
			return
		}
		if !enviarDownloadGlobalLimiter.Allow(enviarDownloadGlobalKey) {
			reject("limite de downloads atingido — tente novamente mais tarde")
			return
		}
		if app.Deezer == nil {
			reject("download de músicas está desativado no momento")
			return
		}
		if activeJobs.Load() >= maxActiveJobs {
			reject("muitos downloads em andamento — tente novamente em alguns minutos")
			return
		}

		jobID := newJobID()
		job := newDownloadJob()
		downloadJobs.Store(jobID, job)
		activeJobs.Add(1)

		clientIP := clientIP(r)
		go runDownloadJob(app, job, jobID, trackID, title, artist, thumbnail, genre, clientIP, isAdmin)

		started := toastPayload{
			Kind: "info", Event: toastEventSend, Title: "Baixando sua música…",
			Message: title + " — " + artist, Cover: thumbnail,
		}
		// O aviso de término só é acompanhado pelo navegador se o admin quiser
		// avisos para esse evento (ver static/js/toast.js).
		if toastWanted(app.toastConfig(r.Context()), toastEventSendDone) {
			started.JobID = jobID
		}
		respondToast(w, r, app, started, true)
		render(w, components.EnviarJobStarted(jobID, title, artist))
	}
}

// runDownloadJob roda inteiramente em background: a requisição HTTP que a
// disparou já respondeu antes dela terminar, então usa um contexto próprio
// (não o da requisição, que seria cancelado no fim do handler) com um
// timeout generoso.
func runDownloadJob(app *App, job *downloadJob, jobID, trackID, title, artist, thumbnail, genre, clientIP string, isAdmin bool) {
	defer func() {
		activeJobs.Add(-1)
		job.finish()
		// Dá tempo de reconexões do EventSource (ex.: aba que estava em
		// segundo plano) pegarem o estado final via replay antes de liberar
		// a memória do job.
		time.AfterFunc(2*time.Minute, func() { downloadJobs.Delete(jobID) })
	}()

	ctx, cancel := context.WithTimeout(app.backgroundContext(), 5*time.Minute)
	defer cancel()

	lastPercent := -1
	result, err := app.Deezer.Download(ctx, trackID, app.Cfg.UploadsDir, func(percent int, _, _ int64) {
		if percent == lastPercent {
			return
		}
		lastPercent = percent
		job.publish(renderFragment(ctx, components.EnviarProgress(title, artist, percent)))
	})
	if err != nil {
		app.Log.Warn("download deezer falhou", "track_id", trackID, "ip", clientIP, "error", err)
		msg := downloadErrorMessage(err, isAdmin)
		job.publish(renderFragment(ctx, components.EnviarError(title, artist, msg, toastAttr(toastPayload{
			Kind: "error", Event: toastEventSendDone, ID: "job-" + jobID, Title: "O envio falhou",
			Message: title + " — " + msg, Cover: thumbnail,
		}))))
		return
	}

	if _, err := app.Uploads.Create(ctx, uploads.CreateInput{
		Title: result.Title, Artist: result.Artist, DeezerID: trackID, Thumbnail: thumbnail,
		Filename: result.Filename, Path: result.Path, Duration: result.Duration, RequestedIP: clientIP,
		Genre: genre,
	}); err != nil {
		app.Log.Error("salvando upload", "error", err)
		job.publish(renderFragment(ctx, components.EnviarError(title, artist, "erro ao salvar — tente novamente", toastAttr(toastPayload{
			Kind: "error", Event: toastEventSendDone, ID: "job-" + jobID, Title: "O envio falhou",
			Message: title + " — erro ao salvar, tente novamente", Cover: thumbnail,
		}))))
		return
	}

	job.publish(renderFragment(ctx, components.EnviarDone(result.Title, result.Artist, toastAttr(toastPayload{
		Kind: "success", Event: toastEventSendDone, ID: "job-" + jobID, Title: "Música enviada!",
		Message: result.Title + " — " + result.Artist + ". Agora ela passa pela avaliação automática.", Cover: thumbnail,
	}))))
}

// downloadErrorMessage monta a mensagem exibida no lugar da linha de
// progresso. Para admins (isAdmin), anexa o erro original — útil para
// diagnosticar falhas sem precisar ir atrás de logs — enquanto usuários
// comuns veem só a mensagem genérica.
func downloadErrorMessage(err error, isAdmin bool) string {
	msg := genericDownloadErrorMessage(err)
	if isAdmin {
		return fmt.Sprintf("%s (%v)", msg, err)
	}
	return msg
}

func genericDownloadErrorMessage(err error) string {
	switch {
	case errors.Is(err, deezerdl.ErrTooLong):
		return fmt.Sprintf("música maior que %d minutos", deezerdl.MaxDurationSeconds/60)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "download demorou demais, tente novamente"
	default:
		return "falha no download, tente novamente"
	}
}

func renderFragment(ctx context.Context, c templ.Component) string {
	var buf strings.Builder
	_ = c.Render(ctx, &buf)
	return buf.String()
}

func handleEnviarProgresso(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		jobID := r.PathValue("jobId")
		v, ok := downloadJobs.Load(jobID)
		if !ok {
			http.Error(w, "job não encontrado", http.StatusNotFound)
			return
		}
		job := v.(*downloadJob)

		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming não suportado", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		ch, history, closed := job.subscribe()
		for _, html := range history {
			writeSSE(w, "progress", html)
		}
		flusher.Flush()

		if closed {
			return
		}
		defer job.unsubscribe(ch)

		ctx := r.Context()
		for {
			select {
			case <-ctx.Done():
				return
			case html, open := <-ch:
				if !open {
					return
				}
				writeSSE(w, "progress", html)
				flusher.Flush()
			}
		}
	}
}

// writeSSE usa sempre o nome de evento "progress": os fragmentos já trazem
// o estado final visual (progresso/sucesso/erro) no próprio HTML, então o
// template só precisa de um único sse-swap="progress" — não há necessidade
// de nomes de evento diferentes por estado. O payload é HTML multi-linha,
// então cada linha precisa do seu próprio prefixo "data: " (framing SSE).
func writeSSE(w http.ResponseWriter, event, data string) {
	fmt.Fprintf(w, "event: %s\n", event)
	for _, line := range strings.Split(data, "\n") {
		fmt.Fprintf(w, "data: %s\n", line)
	}
	fmt.Fprint(w, "\n")
}
