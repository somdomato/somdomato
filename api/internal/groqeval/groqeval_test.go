package groqeval

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/internal/songs"
	"github.com/somdomato/somdomato/api/internal/uploads"
	"github.com/somdomato/somdomato/api/models"
)

func TestPickGenre(t *testing.T) {
	modao := uploads.ArtistGenres{"modao": 3, "geral": 1}
	for _, c := range []struct {
		manual, ai    string
		artist        uploads.ArtistGenres
		genre, source string
	}{
		{"arrocha", "modao", modao, "arrocha", models.GenreManual},
		{"", " Romantico ", modao, "romantico", models.GenreAI},
		{"", "rock", modao, "modao", models.GenreCatalog},
		{"", "", nil, "geral", models.GenreDefault},
	} {
		if g, s := pickGenre(c.manual, c.ai, c.artist); g != c.genre || s != c.source {
			t.Errorf("pickGenre(%q, %q) = %s/%s, esperado %s/%s", c.manual, c.ai, g, s, c.genre, c.source)
		}
	}
}

func TestPauseFor(t *testing.T) {
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	const limit, left, reset = "x-ratelimit-limit-requests", "x-ratelimit-remaining-requests", "x-ratelimit-reset-requests"
	for name, c := range map[string]struct {
		status int
		h      http.Header
		want   time.Duration
	}{
		"folga":          {200, h(limit, "1000", left, "900"), 0},
		"sem cabeçalho":  {200, h(), 0},
		"cota baixa":     {200, h(limit, "1000", left, "299", reset, "2m59.56s"), minPause},
		"reset longo":    {200, h(limit, "100", left, "0", reset, "5h"), 5 * time.Hour},
		"429 curto":      {429, h("retry-after", "7"), minPause},
		"429 longo":      {429, h("retry-after", "7200"), 2 * time.Hour},
		"429 absurdo":    {429, h("retry-after", "1e300"), maxPause},
		"429 sem prazo":  {429, h(), minPause},
		"429 malformado": {429, h("retry-after", "NaN"), minPause},
	} {
		if got := pauseFor(c.status, c.h); got != c.want {
			t.Errorf("%s: %v, esperado %v", name, got, c.want)
		}
	}
}

// Integração: requer DATABASE_URL de um banco descartável.
func testEvaluator(t *testing.T, handler http.HandlerFunc) (*Evaluator, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL não setada — pulando teste de integração")
	}
	if err := db.Migrate(url); err != nil {
		t.Fatal(err)
	}
	pool, err := db.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(context.Background(), `TRUNCATE songs, uploads, groq_calls, groq_pause RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	e := New(&config.Config{GroqAPIKey: "x", GroqModel: "openai/gpt-oss-20b", CoversDir: t.TempDir()},
		pool, uploads.NewStore(pool), songs.NewStore(pool), slog.New(slog.DiscardHandler))
	e.endpoint = srv.URL
	return e, pool
}

func addSong(t *testing.T, e *Evaluator, artist, genre string, n int) {
	t.Helper()
	for i := range n {
		if _, _, err := e.songs.Create(context.Background(), songs.CreateInput{
			Title: fmt.Sprint(genre, i), Artist: artist, Path: fmt.Sprint("/", artist, genre, i), TimeSlots: 15, Rotation: "normal", Genre: genre,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func addUpload(t *testing.T, e *Evaluator, title, artist, genre string) *models.Upload {
	t.Helper()
	id, err := e.uploads.Create(context.Background(), uploads.CreateInput{Title: title, Artist: artist, Path: "/up/" + title, Genre: genre})
	if err != nil {
		t.Fatal(err)
	}
	return getUpload(t, e, id)
}

func getUpload(t *testing.T, e *Evaluator, id int64) *models.Upload {
	t.Helper()
	u, err := e.uploads.GetByID(context.Background(), id)
	if err != nil || u == nil {
		t.Fatalf("upload %d: %v", id, err)
	}
	return u
}

func wantGenre(t *testing.T, u *models.Upload, genre, source string) {
	t.Helper()
	if u.Genre == nil || u.GenreSource == nil || *u.Genre != genre || *u.GenreSource != source {
		t.Errorf("%s: categoria %v/%v, esperado %s/%s", u.Title, u.Genre, u.GenreSource, genre, source)
	}
}

func TestEvaluate(t *testing.T) {
	ctx := context.Background()
	calls, prompt := 0, ""
	e, pool := testEvaluator(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			Messages []struct{ Content string }
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt = body.Messages[1].Content
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"approved\":true,\"genre\":\"romantico\",\"reason\":\"ok\"}"}}]}`)
	})
	addSong(t, e, "Tião Carreiro & Pardinho", "modao", 3)
	addSong(t, e, "Tião Carreiro & Pardinho", "geral", 1)

	e.tick(ctx) // fila vazia não gasta cota
	auto := addUpload(t, e, "a", "Tiao Carreiro e Pardinho feat. Fulano", "")
	wantGenre(t, auto, "modao", models.GenreCatalog)
	manual := addUpload(t, e, "b", "Tião Carreiro & Pardinho", "arrocha")
	wantGenre(t, manual, "arrocha", models.GenreManual)
	if u := addUpload(t, e, "c", "Desconhecido", "invalida"); u.Genre != nil {
		t.Errorf("artista desconhecido não deveria ter categoria: %v", *u.Genre)
	}

	e.tick(ctx)
	e.tick(ctx) // dentro do intervalo: não chama
	if calls != 1 {
		t.Fatalf("%d chamadas, esperado 1", calls)
	}
	if !strings.Contains(prompt, "geral (1), modao (3)") {
		t.Errorf("prompt sem as categorias do artista: %q", prompt)
	}
	wantGenre(t, getUpload(t, e, auto.ID), "romantico", models.GenreAI)

	if _, err := pool.Exec(ctx, `UPDATE groq_calls SET called_at = called_at - interval '6 minutes'`); err != nil {
		t.Fatal(err)
	}
	e.tick(ctx)
	got := getUpload(t, e, manual.ID)
	wantGenre(t, got, "arrocha", models.GenreManual)
	if got.Status != models.UploadApproved || calls != 2 {
		t.Errorf("status %s, %d chamadas", got.Status, calls)
	}
}

func TestDailyCap(t *testing.T) {
	ctx := context.Background()
	e, pool := testEvaluator(t, nil)
	if _, err := pool.Exec(ctx, `INSERT INTO groq_calls (called_at)
		SELECT now() - make_interval(mins => 10 * g) FROM generate_series(1, $1::int) g`, maxCallsPerDay); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.quota.reserve(ctx); ok || err != nil {
		t.Errorf("reserve no teto = %v, %v", ok, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM groq_calls WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.quota.reserve(ctx); !ok || err != nil {
		t.Errorf("reserve abaixo do teto = %v, %v", ok, err)
	}
}

func TestRateLimitedPausesWithoutBlame(t *testing.T) {
	ctx := context.Background()
	calls := 0
	e, pool := testEvaluator(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
	})
	id := addUpload(t, e, "a", "X", "").ID
	for range 3 {
		e.tick(ctx)
		if _, err := pool.Exec(ctx, `UPDATE groq_calls SET called_at = called_at - interval '6 minutes'`); err != nil {
			t.Fatal(err)
		}
	}
	if u := getUpload(t, e, id); u.Status != models.UploadPending || u.Attempts != 0 || calls != 1 {
		t.Errorf("status %s, tentativas %d, chamadas %d", u.Status, u.Attempts, calls)
	}

	// Aprovação pela lista (sem categoria no formulário).
	addSong(t, e, "X", "gaucha", 1)
	if err := e.ManualApprove(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	wantGenre(t, getUpload(t, e, id), "gaucha", models.GenreCatalog)
}
