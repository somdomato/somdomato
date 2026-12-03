// Testes de integração contra um Postgres real. Requer DATABASE_URL
// apontando para um banco de testes descartável (as tabelas são truncadas) —
// pulados automaticamente se a variável não estiver setada.
package songs_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/internal/songs"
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
	if _, err := pool.Exec(context.Background(), `TRUNCATE songs, queue_entries, requests, artist_covers RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncando tabelas: %v", err)
	}
	return pool
}

func insertSong(t *testing.T, pool *pgxpool.Pool, title, artist string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(), `
		INSERT INTO songs (title, artist, path, genre, rotation, time_slots)
		VALUES ($1, $2, $3, 'geral', 'normal', 15) RETURNING id`,
		title, artist, "/tmp/"+title+"-"+artist+".mp3").Scan(&id)
	if err != nil {
		t.Fatalf("inserindo música de teste: %v", err)
	}
	return id
}

func setArtistCover(t *testing.T, pool *pgxpool.Pool, artist, path string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO artist_covers (artist_name, cover_path, source) VALUES ($1, $2, 'teste')`, artist, path); err != nil {
		t.Fatalf("inserindo capa de artista: %v", err)
	}
}

func coverOf(t *testing.T, store *songs.Store, id int64) string {
	t.Helper()
	s, err := store.GetByID(context.Background(), id)
	if err != nil || s == nil {
		t.Fatalf("buscando música %d: %v", id, err)
	}
	return s.Cover
}

func update(t *testing.T, store *songs.Store, id int64, title, artist string) {
	t.Helper()
	err := store.Update(context.Background(), id, songs.UpdateInput{
		Title: title, Artist: artist, Genre: "geral", Rotation: "normal", TimeSlots: 15,
		Path: "/tmp/" + title + "-" + artist + ".mp3",
	})
	if err != nil {
		t.Fatalf("atualizando música: %v", err)
	}
}

// Caso real: "Laco Aberto — Althair e Alexandre" corrigida no admin para
// "Laço Aberto — Althair & Alexandre" perdia a capa, que vinha só de
// artist_covers (ligada pelo nome do artista).
func TestUpdateMovesArtistCoverWhenOldArtistIsLeftEmpty(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	const path = "/covers/artistas/althair-e-alexandre/cover.webp"
	id := insertSong(t, pool, "Laco Aberto", "Althair e Alexandre")
	setArtistCover(t, pool, "Althair e Alexandre", path)

	update(t, store, id, "Laço Aberto", "Althair & Alexandre")

	if got := coverOf(t, store, id); got != path {
		t.Fatalf("capa = %q, quer %q", got, path)
	}
	var oldRows int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM artist_covers WHERE artist_name = 'Althair e Alexandre'`).Scan(&oldRows)
	if oldRows != 0 {
		t.Fatalf("linha do nome antigo deveria ter sido movida, sobraram %d", oldRows)
	}
}

func TestUpdateFieldCopiesArtistCoverWhenOldArtistKeepsSongs(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	const path = "/covers/artistas/a-e-b/cover.webp"
	id := insertSong(t, pool, "Uma", "A e B")
	other := insertSong(t, pool, "Outra", "A e B")
	setArtistCover(t, pool, "A e B", path)

	if err := store.UpdateField(context.Background(), id, "artist", "A & B"); err != nil {
		t.Fatalf("UpdateField: %v", err)
	}

	if got := coverOf(t, store, id); got != path {
		t.Fatalf("capa da música editada = %q, quer %q", got, path)
	}
	if got := coverOf(t, store, other); got != path {
		t.Fatalf("capa da outra música = %q, quer %q", got, path)
	}
}

func TestUpdateKeepsExistingCoverOfNewArtist(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	id := insertSong(t, pool, "Uma", "Velho")
	setArtistCover(t, pool, "Velho", "/covers/artistas/velho/cover.webp")
	setArtistCover(t, pool, "Novo", "/covers/artistas/novo/cover.webp")

	update(t, store, id, "Uma", "Novo")

	if got := coverOf(t, store, id); got != "/covers/artistas/novo/cover.webp" {
		t.Fatalf("capa = %q, quer a do artista novo", got)
	}
}

func TestUpdateFieldTitleOnUnknownSongReturnsNotFound(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	if err := store.UpdateField(context.Background(), 999, "title", "x"); err == nil {
		t.Fatal("esperava erro para música inexistente")
	}
}
