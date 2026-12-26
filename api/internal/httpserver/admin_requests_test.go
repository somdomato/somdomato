package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/internal/protections"
	"github.com/somdomato/somdomato/api/internal/queue"
	"github.com/somdomato/somdomato/api/internal/requests"
)

// O pedido sai de `requests` quando o Liquidsoap pré-carrega a faixa, mas
// precisa continuar visível em /admin/pedidos.
func TestAdminRequestsShowsServed(t *testing.T) {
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
	if _, err := pool.Exec(ctx, `TRUNCATE songs, queue_entries, requests RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO songs (title, artist, path, genre, rotation, time_slots)
		VALUES ('Você Pediu', 'Dupla', '/tmp/a.mp3', 'geral', 'normal', 15) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}

	prot := protections.NewStore(pool)
	q := queue.NewStore(pool, prot)
	app := &App{Pool: pool, Log: slog.Default(), Queue: q, Requests: requests.NewStore(pool, prot, q)}
	get := func(url string) string {
		r := httptest.NewRequest(http.MethodGet, url, nil)
		r.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		handleAdminRequestsList(app)(w, r)
		return w.Body.String()
	}

	if _, err := app.Requests.Add(ctx, id, "Zeca", true); err != nil {
		t.Fatal(err)
	}
	if body := get("/admin/pedidos"); !strings.Contains(body, "1 pedido(s) pendente(s)") || !strings.Contains(body, "Nenhum pedido atendido ainda") {
		t.Fatalf("pedido na fila não apareceu só como pendente: %s", body)
	}

	// Mesma sequência de handleGetMusic.
	e, err := q.PopNext(ctx, "geral")
	if err != nil || e == nil || e.RequestID == nil {
		t.Fatalf("PopNext: %+v %v", e, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM requests WHERE id = $1`, *e.RequestID); err != nil {
		t.Fatal(err)
	}
	body := get("/admin/pedidos?q=voce")
	for _, want := range []string{"0 pedido(s) pendente(s)", "Você Pediu", "Zeca", "A seguir"} {
		if !strings.Contains(body, want) {
			t.Errorf("faltou %q em: %s", want, body)
		}
	}
	if body := get("/admin/pedidos?q=outra"); strings.Contains(body, "Você Pediu") {
		t.Error("filtro ignorado nos pedidos atendidos")
	}
}
