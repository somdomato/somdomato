// Testes de integração contra um Postgres real. Requer DATABASE_URL
// apontando para um banco de testes descartável (as tabelas são truncadas) —
// pulados automaticamente se a variável não estiver setada.
package songs_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/config"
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

// Caso real: "Cezar & Paulinho" e "Cézar & Paulinho" têm a mesma URL, e a
// página do artista só mostrava as músicas de uma das grafias.
func TestArtistSpellingsWithSameSlugAreMerged(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	ctx := context.Background()
	insertSong(t, pool, "Encantos", "Cezar & Paulinho")
	insertSong(t, pool, "Descaminhos", "Cézar & Paulinho")
	insertSong(t, pool, "Tijolada", "Cézar & Paulinho")
	insertSong(t, pool, "Outra", "Cezar")
	setArtistCover(t, pool, "Cezar & Paulinho", "/covers/cp.webp")
	setArtistCover(t, pool, "Cézar & Paulinho", "") // busca automática sem resultado

	for _, name := range []string{"Cezar & Paulinho", "Cézar & Paulinho"} {
		list, err := store.ListByArtist(ctx, name)
		if err != nil || len(list) != 3 {
			t.Fatalf("ListByArtist(%q) = %d músicas (err %v), quer 3", name, len(list), err)
		}
	}

	cards, err := store.ListArtistsWithCovers(ctx)
	if err != nil || len(cards) != 2 {
		t.Fatalf("cards = %+v (err %v), quer 2", cards, err)
	}
	for _, c := range cards {
		if c.Name == "Cezar" {
			continue
		}
		if c.Name != "Cézar & Paulinho" || c.SongCount != 3 || c.Cover != "/covers/cp.webp" {
			t.Fatalf("card = %+v", c)
		}
	}

	// Envio com a grafia minoritária entra com o nome canônico.
	id, created, err := store.Create(ctx, songs.CreateInput{
		Title: "Nova", Artist: "CEZAR & PAULINHO", Path: "/tmp/nova.ogg", TimeSlots: 15, Rotation: "normal", Genre: "geral",
	})
	if err != nil || !created {
		t.Fatalf("Create: created=%v err=%v", created, err)
	}
	if s, err := store.GetByID(ctx, id); err != nil || s.Artist != "Cézar & Paulinho" {
		t.Fatalf("artista gravado = %+v (err %v)", s, err)
	}

	// Renomear pela página junta todas as grafias e preserva a capa.
	if err := store.RenameArtist(ctx, "Cézar & Paulinho", "Cezar e Paulinho"); err != nil {
		t.Fatalf("RenameArtist: %v", err)
	}
	names, err := store.ListArtists(ctx)
	if err != nil || len(names) != 2 || names[0] != "Cezar e Paulinho" {
		t.Fatalf("artistas = %v (err %v)", names, err)
	}
	if got := coverOf(t, store, id); got != "/covers/cp.webp" {
		t.Fatalf("capa após renomear = %q", got)
	}
}

func TestCreateKeepsNewArtistName(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	insertSong(t, pool, "Uma", "Clayton Romário")
	id, _, err := store.Create(context.Background(), songs.CreateInput{
		Title: "Duas", Artist: "Clayton & Romário", Path: "/tmp/duas.ogg", TimeSlots: 15, Rotation: "normal", Genre: "geral",
	})
	if err != nil {
		t.Fatal(err)
	}
	if s, err := store.GetByID(context.Background(), id); err != nil || s.Artist != "Clayton & Romário" {
		t.Fatalf("artista gravado = %+v (err %v)", s, err)
	}
}

// Descurtir baixa o peso; desfazer devolve ao ponto de partida — inclusive
// numa música que já está em ultraleve, que antes subia para "leve".
func TestVoteDislikeLowersAndUndoRestores(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	ctx := context.Background()
	id := insertSong(t, pool, "Uma", "A")

	vote := func(ip string, v int, want config.RotationType) {
		t.Helper()
		res, err := store.Vote(ctx, id, ip, v)
		if err != nil {
			t.Fatalf("Vote: %v", err)
		}
		if res.Rotation != want {
			t.Fatalf("rotação = %q, quer %q", res.Rotation, want)
		}
	}
	vote("ip1", -1, config.RotationLeve)
	vote("ip1", -1, config.RotationNormal)

	if err := store.UpdateField(ctx, id, "rotation", "ultraleve"); err != nil {
		t.Fatal(err)
	}
	vote("ip1", -1, config.RotationUltraleve)
	vote("ip1", -1, config.RotationUltraleve)
}

// A rotação escolhida pelo admin vale como novo ponto de partida: o voto
// seguinte não pode desfazê-la por causa do saldo acumulado antes.
func TestAdminRotationIsNewVoteBaseline(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	ctx := context.Background()
	id := insertSong(t, pool, "Uma", "A")
	if _, err := pool.Exec(ctx, `UPDATE songs SET rotation = 'ultraleve', dislikes_count = 30, vote_shift = -2 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateField(ctx, id, "rotation", "pesado"); err != nil {
		t.Fatal(err)
	}
	res, err := store.Vote(ctx, id, "ip1", -1) // saldo -31: cruza um limiar
	if err != nil {
		t.Fatal(err)
	}
	if res.Rotation != config.RotationNormal {
		t.Fatalf("rotação = %q, quer normal (um degrau abaixo de pesado)", res.Rotation)
	}
}

func TestAdminListLastPlayedAndVersion(t *testing.T) {
	pool := testPool(t)
	store := songs.NewStore(pool)
	ctx := context.Background()
	version := func() string {
		t.Helper()
		v, err := store.AdminListVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	changed := func(what string, do func()) {
		t.Helper()
		before := version()
		do()
		if version() == before {
			t.Fatalf("%s não mudou a versão da lista", what)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	var old, never, onAir int64
	changed("música nova", func() { old = insertSong(t, pool, "Antiga", "A") })
	never = insertSong(t, pool, "Nunca", "B")
	onAir = insertSong(t, pool, "No ar", "C")
	exec(`INSERT INTO queue_entries (genre, song_id, status, started_at) VALUES
		('geral', $1, 'played', now() - interval '3 days'), ('geral', $1, 'played', now() - interval '2 days'),
		('geral', $2, 'skipped', now()), ('geral', $2, 'scheduled', NULL)`, old, never)
	changed("faixa no ar", func() {
		exec(`INSERT INTO queue_entries (genre, song_id, status, started_at) VALUES ('geral', $1, 'current', now())`, onAir)
	})
	changed("edição", func() { exec(`UPDATE songs SET title = 'Outra' WHERE id = $1`, never) })
	if version() != version() {
		t.Fatal("versão mudou sem mudança na lista")
	}

	last, err := store.LastPlayed(ctx, []int64{old, never, onAir})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := last[never]; ok || len(last) != 2 || !last[onAir].After(last[old]) {
		t.Fatalf("últimas execuções inesperadas: %v", last)
	}

	for _, desc := range []bool{true, false} {
		list, err := store.ListPaged(ctx, "", "played", desc, 0, 0)
		if err != nil || len(list) != 3 {
			t.Fatalf("ListPaged: %d músicas, err %v", len(list), err)
		}
		want := []int64{onAir, old, never}
		if !desc {
			want = []int64{never, old, onAir}
		}
		for i, id := range want {
			if list[i].ID != id {
				t.Fatalf("desc=%v: posição %d = %d, quer %d", desc, i, list[i].ID, id)
			}
		}
	}
	changed("remoção", func() { exec(`DELETE FROM songs WHERE id = $1`, old) })
}
