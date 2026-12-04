// Testes de integração contra um Postgres real (não faz sentido mockar
// pgx para exercitar as invariantes transacionais que são o motivo de ser
// deste pacote). Requer DATABASE_URL apontando para um banco de testes
// descartável — pulados automaticamente se a variável não estiver setada.
package queue_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/internal/protections"
	"github.com/somdomato/somdomato/api/internal/queue"
	"github.com/somdomato/somdomato/api/models"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL não setada — pulando teste de integração")
	}

	if err := db.Migrate(url); err != nil {
		t.Fatalf("aplicando migrations: %v", err)
	}

	pool, err := db.Open(context.Background(), url)
	if err != nil {
		t.Fatalf("abrindo pool: %v", err)
	}
	t.Cleanup(pool.Close)

	// Isola cada teste: trunca tudo que a suíte mexe (CASCADE cobre
	// requests/queue_entries via FK em songs).
	_, err = pool.Exec(context.Background(), `TRUNCATE songs, queue_entries, requests RESTART IDENTITY CASCADE`)
	if err != nil {
		t.Fatalf("truncando tabelas: %v", err)
	}
	return pool
}

func insertSong(t *testing.T, pool *pgxpool.Pool, title, artist, genre, rotation string) int64 {
	t.Helper()
	var id int64
	path := "/tmp/" + title + "-" + artist + ".mp3"
	err := pool.QueryRow(context.Background(), `
		INSERT INTO songs (title, artist, path, genre, rotation, time_slots)
		VALUES ($1, $2, $3, $4, $5, 15) RETURNING id`,
		title, artist, path, genre, rotation).Scan(&id)
	if err != nil {
		t.Fatalf("inserindo música de teste: %v", err)
	}
	// Arquivo precisa existir em disco — EnsureQueue/PopNext descartam
	// músicas cujo path não existe (proteção contra catálogo dessincronizado).
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("criando arquivo fake: %v", err)
	}
	f.Close()
	t.Cleanup(func() { os.Remove(f.Name()) })
	return id
}

func TestEnsureQueue_FillsUpToQueueSize(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()

	for i := 0; i < 15; i++ {
		insertSong(t, pool, "Song", "Artist"+string(rune('A'+i)), "geral", "normal")
	}

	if err := store.EnsureQueue(ctx, "geral"); err != nil {
		t.Fatalf("EnsureQueue: %v", err)
	}

	entries, err := store.GetQueue(ctx, "geral")
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if len(entries) != queue.QueueSize {
		t.Fatalf("esperava %d itens na fila, obteve %d", queue.QueueSize, len(entries))
	}

	// Chamar de novo não deve adicionar mais nada (fila já cheia).
	if err := store.EnsureQueue(ctx, "geral"); err != nil {
		t.Fatalf("EnsureQueue (segunda chamada): %v", err)
	}
	entries2, _ := store.GetQueue(ctx, "geral")
	if len(entries2) != queue.QueueSize {
		t.Fatalf("EnsureQueue duplicou entradas: esperava %d, obteve %d", queue.QueueSize, len(entries2))
	}
}

func TestSyncRequestsInQueue_RequestsTakePriorityOverAutoDJ(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()

	autodjID := insertSong(t, pool, "AutoDJSong", "AutoDJArtist", "geral", "normal")
	requestedID := insertSong(t, pool, "RequestedSong", "RequestedArtist", "geral", "normal")

	if err := store.EnsureQueue(ctx, "geral"); err != nil {
		t.Fatalf("EnsureQueue: %v", err)
	}

	var requestID int64
	err := pool.QueryRow(ctx, `INSERT INTO requests (song_id, genre, "order") VALUES ($1, 'geral', 0) RETURNING id`, requestedID).Scan(&requestID)
	if err != nil {
		t.Fatalf("inserindo pedido: %v", err)
	}
	if err := store.SyncRequestsInQueue(ctx, "geral"); err != nil {
		t.Fatalf("SyncRequestsInQueue: %v", err)
	}

	entries, err := store.GetQueue(ctx, "geral")
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("fila vazia após sync")
	}
	if entries[0].SongID != requestedID {
		t.Fatalf("pedido deveria vir primeiro na fila; primeiro item é songID=%d (esperado %d)", entries[0].SongID, requestedID)
	}
	if entries[0].Source != models.SourceRequest {
		t.Fatalf("esperava source=request no primeiro item, obteve %s", entries[0].Source)
	}

	_ = autodjID // apenas garante que há mais de uma música no catálogo
}

func TestSetCurrent_OnlyOneCurrentPerGenre(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()

	songA := insertSong(t, pool, "SongA", "ArtistA", "geral", "normal")
	songB := insertSong(t, pool, "SongB", "ArtistB", "geral", "normal")

	if _, err := store.SetCurrent(ctx, queue.SetCurrentParams{Genre: "geral", SongID: songA}); err != nil {
		t.Fatalf("SetCurrent (A): %v", err)
	}
	if _, err := store.SetCurrent(ctx, queue.SetCurrentParams{Genre: "geral", SongID: songB}); err != nil {
		t.Fatalf("SetCurrent (B): %v", err)
	}

	var currentCount int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM queue_entries WHERE genre = 'geral' AND status = 'current'`).Scan(&currentCount)
	if err != nil {
		t.Fatalf("contando linhas current: %v", err)
	}
	if currentCount != 1 {
		t.Fatalf("esperava exatamente 1 linha current, obteve %d — índice único parcial não está sendo respeitado", currentCount)
	}

	var playedCount int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM queue_entries WHERE genre = 'geral' AND status = 'played' AND song_id = $1`, songA).Scan(&playedCount)
	if err != nil {
		t.Fatalf("contando played: %v", err)
	}
	if playedCount != 1 {
		t.Fatalf("esperava a música A rebaixada para played, obteve count=%d", playedCount)
	}
}

// insertPending cria uma linha "pending" servida há `ago` atrás.
func insertPending(t *testing.T, pool *pgxpool.Pool, songID int64, ago string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(), `
		INSERT INTO queue_entries (genre, song_id, status, source, served_at)
		VALUES ('geral', $1, 'pending', 'autodj', now() - $2::interval) RETURNING id`, songID, ago).Scan(&id)
	if err != nil {
		t.Fatalf("inserindo pending: %v", err)
	}
	return id
}

func statusOf(t *testing.T, pool *pgxpool.Pool, id int64) string {
	t.Helper()
	var status string
	if err := pool.QueryRow(context.Background(), `SELECT status FROM queue_entries WHERE id = $1`, id).Scan(&status); err != nil {
		t.Fatalf("lendo status: %v", err)
	}
	return status
}

func TestFlushStalePending_KeepsInFlightAndSkipsOlder(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()

	songA := insertSong(t, pool, "SongA", "ArtistA", "geral", "normal")
	songB := insertSong(t, pool, "SongB", "ArtistB", "geral", "normal")
	songC := insertSong(t, pool, "SongC", "ArtistC", "geral", "normal")

	orphan := insertPending(t, pool, songA, "10 minutes")  // nunca tocou
	inFlight := insertPending(t, pool, songB, "4 minutes") // on_track a caminho
	next := insertPending(t, pool, songC, "0 seconds")     // recém-servida

	flushed, err := store.FlushStalePending(ctx, "geral", next)
	if err != nil {
		t.Fatalf("FlushStalePending: %v", err)
	}
	if flushed != 1 {
		t.Fatalf("esperava 1 pending descartada, obteve %d", flushed)
	}
	if got := statusOf(t, pool, orphan); got != "skipped" {
		t.Fatalf("pending órfã: esperava skipped, obteve %s", got)
	}
	if got := statusOf(t, pool, inFlight); got != "pending" {
		t.Fatalf("pending em trânsito: esperava continuar pending, obteve %s", got)
	}

	// O on_track da faixa em trânsito chega depois do prefetch: deve
	// promover a própria linha, não criar uma "admin" avulsa.
	if _, err := store.SetCurrent(ctx, queue.SetCurrentParams{Genre: "geral", SongID: songB}); err != nil {
		t.Fatalf("SetCurrent: %v", err)
	}
	if got := statusOf(t, pool, inFlight); got != "current" {
		t.Fatalf("faixa em trânsito: esperava current, obteve %s", got)
	}
	if got := statusOf(t, pool, next); got != "pending" {
		t.Fatalf("próxima faixa: esperava continuar pending, obteve %s", got)
	}
}

func TestSetCurrent_SkipsPendingServedBefore(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()

	songA := insertSong(t, pool, "SongA", "ArtistA", "geral", "normal")
	songB := insertSong(t, pool, "SongB", "ArtistB", "geral", "normal")

	// Ex.: restart do Liquidsoap — A foi servida e nunca tocou; B tocou.
	orphan := insertPending(t, pool, songA, "5 minutes")
	playing := insertPending(t, pool, songB, "0 seconds")

	if _, err := store.SetCurrent(ctx, queue.SetCurrentParams{Genre: "geral", SongID: songB}); err != nil {
		t.Fatalf("SetCurrent: %v", err)
	}
	if got := statusOf(t, pool, orphan); got != "skipped" {
		t.Fatalf("pending anterior: esperava skipped, obteve %s", got)
	}
	if got := statusOf(t, pool, playing); got != "current" {
		t.Fatalf("faixa no ar: esperava current, obteve %s", got)
	}
}

func setExclusivePct(t *testing.T, pool *pgxpool.Pool, pct string) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO settings (key, value) VALUES ('genre_exclusive_threshold_pct', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, pct)
	if err != nil {
		t.Fatalf("gravando percentual: %v", err)
	}
	t.Cleanup(func() {
		pool.Exec(context.Background(), `DELETE FROM settings WHERE key = 'genre_exclusive_threshold_pct'`)
	})
}

// fillGenreCatalog cria um catálogo com 3 músicas gaúchas de um único
// artista e 47 de outros gêneros (gaúcha = 6% do total).
func fillGenreCatalog(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for i := 0; i < 3; i++ {
		insertSong(t, pool, "Gaucha"+string(rune('A'+i)), "Gaiteiro", "gaucha", "normal")
	}
	for i := 0; i < 47; i++ {
		insertSong(t, pool, "Outra"+string(rune('A'+i)), "Artista"+string(rune('A'+i)), "geral", "normal")
	}
}

func queueGenres(t *testing.T, store *queue.Store, genre string) []string {
	t.Helper()
	entries, err := store.GetQueue(context.Background(), genre)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Genre)
	}
	return out
}

func TestEnsureQueue_ExclusiveGenreNeverPlaysOtherGenres(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()
	setExclusivePct(t, pool, "2")
	fillGenreCatalog(t, pool)

	// Várias rodadas de consumo: as proteções (artista recente) esgotam o
	// gênero logo na primeira, mas a rádio exclusiva não pode vazar.
	for round := 0; round < 8; round++ {
		if err := store.EnsureQueue(ctx, "gaucha"); err != nil {
			t.Fatalf("EnsureQueue: %v", err)
		}
		genres := queueGenres(t, store, "gaucha")
		if len(genres) == 0 {
			t.Fatalf("rodada %d: fila vazia — rádio ficaria muda", round)
		}
		for _, g := range genres {
			if g != "gaucha" {
				t.Fatalf("rodada %d: rádio exclusiva recebeu música de %q", round, g)
			}
		}
		entry, err := store.PopNext(ctx, "gaucha")
		if err != nil || entry == nil {
			t.Fatalf("PopNext: entry=%v err=%v", entry, err)
		}
		if _, err := store.SetCurrent(ctx, queue.SetCurrentParams{Genre: "gaucha", SongID: entry.SongID}); err != nil {
			t.Fatalf("SetCurrent: %v", err)
		}
	}
}

func TestEnsureQueue_BelowThresholdFallsBackToWholeCatalog(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()
	setExclusivePct(t, pool, "50") // gaúcha tem só 6%: não é exclusiva
	fillGenreCatalog(t, pool)

	sawOther := false
	for round := 0; round < 8 && !sawOther; round++ {
		if err := store.EnsureQueue(ctx, "gaucha"); err != nil {
			t.Fatalf("EnsureQueue: %v", err)
		}
		for _, g := range queueGenres(t, store, "gaucha") {
			if g != "gaucha" {
				sawOther = true
			}
		}
		entry, err := store.PopNext(ctx, "gaucha")
		if err != nil || entry == nil {
			t.Fatalf("PopNext: entry=%v err=%v", entry, err)
		}
		if _, err := store.SetCurrent(ctx, queue.SetCurrentParams{Genre: "gaucha", SongID: entry.SongID}); err != nil {
			t.Fatalf("SetCurrent: %v", err)
		}
	}
	if !sawOther {
		t.Fatal("abaixo do percentual a rádio deveria completar com o catálogo inteiro")
	}
}

// Faixas de outros gêneros agendadas enquanto a rádio estava abaixo do
// percentual não podem continuar na fila depois que ela vira exclusiva.
func TestEnsureQueue_PurgesForeignScheduledWhenExclusive(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()
	setExclusivePct(t, pool, "50")
	fillGenreCatalog(t, pool)

	sawOther := false
	for round := 0; round < 8 && !sawOther; round++ {
		if err := store.EnsureQueue(ctx, "gaucha"); err != nil {
			t.Fatalf("EnsureQueue: %v", err)
		}
		for _, g := range queueGenres(t, store, "gaucha") {
			if g != "gaucha" {
				sawOther = true
			}
		}
		if sawOther {
			break
		}
		entry, err := store.PopNext(ctx, "gaucha")
		if err != nil || entry == nil {
			t.Fatalf("PopNext: entry=%v err=%v", entry, err)
		}
		if _, err := store.SetCurrent(ctx, queue.SetCurrentParams{Genre: "gaucha", SongID: entry.SongID}); err != nil {
			t.Fatalf("SetCurrent: %v", err)
		}
	}
	if !sawOther {
		t.Fatal("pré-condição: esperava faixas de outros gêneros na fila")
	}

	setExclusivePct(t, pool, "2")
	if err := store.EnsureQueue(ctx, "gaucha"); err != nil {
		t.Fatalf("EnsureQueue: %v", err)
	}
	for _, g := range queueGenres(t, store, "gaucha") {
		if g != "gaucha" {
			t.Fatalf("rádio exclusiva manteve na fila música de %q", g)
		}
	}
}

// Pedido feito depois de o Liquidsoap já ter pré-carregado a próxima faixa
// (pending): a pré-carregada toca antes, então "Próximas" tem que mostrá-la
// no topo, e o pedido logo em seguida.
func TestGetQueue_PendingComesBeforeLaterRequest(t *testing.T) {
	pool := testPool(t)
	store := queue.NewStore(pool, protections.NewStore(pool))
	ctx := context.Background()

	insertSong(t, pool, "AutoA", "ArtistA", "geral", "normal")
	insertSong(t, pool, "AutoB", "ArtistB", "geral", "normal")
	requestedID := insertSong(t, pool, "Requested", "ArtistR", "geral", "normal")

	if err := store.EnsureQueue(ctx, "geral"); err != nil {
		t.Fatalf("EnsureQueue: %v", err)
	}
	// Remove a música pedida da parte AutoDJ para o cenário ficar claro.
	if _, err := pool.Exec(ctx, `DELETE FROM queue_entries WHERE song_id = $1`, requestedID); err != nil {
		t.Fatalf("limpando fila: %v", err)
	}
	preloaded, err := store.PopNext(ctx, "geral")
	if err != nil || preloaded == nil {
		t.Fatalf("PopNext: %v (entry=%v)", err, preloaded)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO requests (song_id, genre, "order") VALUES ($1, 'geral', 0)`, requestedID); err != nil {
		t.Fatalf("inserindo pedido: %v", err)
	}
	if err := store.SyncRequestsInQueue(ctx, "geral"); err != nil {
		t.Fatalf("SyncRequestsInQueue: %v", err)
	}

	entries, err := store.GetQueue(ctx, "geral")
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if len(entries) < 2 {
		t.Fatalf("fila curta demais: %d itens", len(entries))
	}
	if entries[0].QueueEntryID != preloaded.QueueEntryID {
		t.Fatalf("faixa pré-carregada deveria vir primeiro; primeiro item é songID=%d (esperado %d)", entries[0].SongID, preloaded.SongID)
	}
	if entries[1].SongID != requestedID || entries[1].Source != models.SourceRequest {
		t.Fatalf("pedido deveria vir logo após a pré-carregada; segundo item é songID=%d source=%s", entries[1].SongID, entries[1].Source)
	}
}
