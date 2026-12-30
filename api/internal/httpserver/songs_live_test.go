package httpserver

import (
	"bufio"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/internal/songs"
	"github.com/somdomato/somdomato/api/internal/sse"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

// Uma música gravada fora dos handlers (ex.: envio aprovado) precisa avisar
// quem está com /admin/musicas aberta e aparecer na tabela recarregada.
func TestSongsLiveNotifiesNewSong(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL não setada — pulando teste de integração")
	}
	if err := db.Migrate(dsn); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `TRUNCATE songs, queue_entries, requests RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}

	app := &App{Pool: pool, Log: slog.Default(), Songs: songs.NewStore(pool), SongsHub: sse.NewHub()}
	go app.RunSongsLive(ctx)
	srv := httptest.NewServer(handleAdminSongsEvents(app))
	defer srv.Close()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	waitEvent := func() {
		t.Helper()
		for lines.Scan() {
			if lines.Text() == "event: musicas" {
				return
			}
		}
		t.Fatalf("stream terminou sem o evento: %v", lines.Err())
	}

	waitEvent() // primeira leitura do estado
	if _, err := pool.Exec(ctx, `
		WITH s AS (INSERT INTO songs (title, artist, path) VALUES ('Recém-baixada', 'B', '/tmp/a.ogg') RETURNING id)
		INSERT INTO queue_entries (genre, song_id, status, started_at) SELECT 'geral', id, 'current', now() FROM s`); err != nil {
		t.Fatal(err)
	}
	waitEvent()

	list, info := loadAdminSongs(ctx, app, songsPageFromValues(nil))
	if len(list) != 1 || list[0].LastPlayedAt == nil {
		t.Fatalf("lista inesperada: %+v", list)
	}
	var b strings.Builder
	if err := admintpl.SongsTable(list, "", info).Render(ctx, &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Recém-baixada", "Última execução", `datetime="` + list[0].LastPlayedAt.UTC().Format(time.RFC3339)} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("tabela sem %q", want)
		}
	}
}
