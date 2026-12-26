package httpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/internal/protections"
	"github.com/somdomato/somdomato/api/internal/queue"
	"github.com/somdomato/somdomato/api/internal/requests"
	"github.com/somdomato/somdomato/api/internal/songs"
	"github.com/somdomato/somdomato/api/internal/sse"
)

// O apelido de quem pediu logado precisa sobreviver a requests → fila → no ar.
func TestNowPlayingRequestedBy(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL não setada — pulando teste de integração")
	}
	if err := db.Migrate(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	prot := protections.NewStore(pool)
	q := queue.NewStore(pool, prot)
	app := &App{
		Cfg: &config.Config{JWTSecret: "s"}, Pool: pool, Log: slog.Default(),
		Auth: auth.NewStore(pool), Songs: songs.NewStore(pool), Queue: q,
		Requests: requests.NewStore(pool, prot, q), Hub: sse.NewHub(),
	}
	token, err := auth.IssueAccountToken("s", "Zeca", false)
	if err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		cookie *http.Cookie
		want   string
	}{
		"logado":    {&http.Cookie{Name: sessionCookieName, Value: token}, "Zeca"},
		"visitante": {nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, `TRUNCATE songs, queue_entries, requests RESTART IDENTITY CASCADE`); err != nil {
				t.Fatal(err)
			}
			var id int64
			if err := pool.QueryRow(ctx, `INSERT INTO songs (title, artist, path, genre, rotation, time_slots)
				VALUES ('A', 'B', '/tmp/a.mp3', 'geral', 'normal', 15) RETURNING id`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			// requested_by vindo do formulário é ignorado: seria fácil se passar por outro.
			form := url.Values{"song_id": {strconv.FormatInt(id, 10)}, "requested_by": {"Outro"}}
			r := httptest.NewRequest("POST", "/pedidos/solicitar", strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tc.cookie != nil {
				r.AddCookie(tc.cookie)
			}
			w := httptest.NewRecorder()
			handlePedidosSolicitar(app)(w, r)
			if !strings.Contains(w.Body.String(), "Pedido adicionado") {
				t.Fatalf("pedido recusado: %s", w.Body)
			}

			if e, err := q.PopNext(ctx, "geral"); err != nil || e == nil || e.SongID != id {
				t.Fatalf("PopNext: %+v %v", e, err)
			}
			if _, err := q.SetCurrent(ctx, queue.SetCurrentParams{Genre: "geral", SongID: id}); err != nil {
				t.Fatal(err)
			}
			w = httptest.NewRecorder()
			handleNowPlayingAPI(app)(w, httptest.NewRequest("GET", "/api/now-playing", nil))
			var got struct {
				Now struct {
					ID          int64
					Requested   bool
					RequestedBy string
				}
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Now.ID != id || !got.Now.Requested || got.Now.RequestedBy != tc.want {
				t.Fatalf("now = %+v, queria requestedBy %q", got.Now, tc.want)
			}
		})
	}
}
