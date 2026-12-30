// Package songs é o repositório do catálogo — usado pelas páginas públicas
// (busca/artistas) e pelo admin (CRUD de tags).
package songs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/cover"
	"github.com/somdomato/somdomato/api/internal/rotation"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/slug"
)

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// selectFields usa a capa da música com fallback pra capa do artista (ver
// cover.FallbackSQL) — exige `FROM songs s LEFT JOIN artist_covers ac ON
// ac.artist_name = s.artist` na query.
const selectFields = `s.id, s.title, s.artist, s.album, s.path, ` + cover.FallbackSQL + `, s.time_slots, s.rotation, s.genre, s.allowed_in_general, s.requests_count, s.likes_count, s.created_at`

const selectFrom = `FROM songs s LEFT JOIN artist_covers ac ON ac.artist_name = s.artist`

func scanSong(row pgx.Row) (models.Song, error) {
	var s models.Song
	err := row.Scan(&s.ID, &s.Title, &s.Artist, &s.Album, &s.Path, &s.Cover, &s.TimeSlots,
		&s.Rotation, &s.Genre, &s.AllowedInGeneral, &s.RequestsCount, &s.LikesCount, &s.CreatedAt)
	return s, err
}

func (s *Store) GetByID(ctx context.Context, id int64) (*models.Song, error) {
	song, err := scanSong(s.pool.QueryRow(ctx, `SELECT `+selectFields+` `+selectFrom+` WHERE s.id = $1`, id))
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscando música por id: %w", err)
	}
	return &song, nil
}

// Search retorna músicas cujo título ou artista contém `query` (case e
// acento insensitive — "voce" encontra "Você"), limitado a `limit`
// resultados — usado em Pedidos.
func (s *Store) Search(ctx context.Context, query string, limit int) ([]models.Song, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+selectFields+` `+selectFrom+`
		WHERE unaccent(s.title) ILIKE unaccent('%' || $1 || '%') OR unaccent(s.artist) ILIKE unaccent('%' || $1 || '%')
		ORDER BY s.artist, s.title LIMIT $2`, query, limit)
	if err != nil {
		return nil, fmt.Errorf("buscando músicas: %w", err)
	}
	defer rows.Close()
	return scanAll(rows)
}

// artistVariants devolve todas as grafias do catálogo que caem na mesma URL
// de `artist` (ex.: "Cezar & Paulinho" e "Cézar & Paulinho"), a canônica
// primeiro (ver ListArtists). Vazio se o artista não está no catálogo. Nome
// sem slug (só símbolos) só combina com ele mesmo.
func (s *Store) artistVariants(ctx context.Context, artist string) ([]string, error) {
	all, err := s.ListArtists(ctx)
	if err != nil {
		return nil, err
	}
	wanted := slug.Make(artist)
	var out []string
	for _, a := range all {
		if a == artist || (wanted != "" && slug.Make(a) == wanted) {
			out = append(out, a)
		}
	}
	return out, nil
}

// ListByArtist lista as músicas do artista, juntando todas as grafias do
// nome que compartilham a mesma URL (ver artistVariants).
func (s *Store) ListByArtist(ctx context.Context, artist string) ([]models.Song, error) {
	names, err := s.artistVariants(ctx, artist)
	if err != nil {
		return nil, err
	}
	// s.id desempata títulos iguais: slug.SongSlugs depende da ordem.
	rows, err := s.pool.Query(ctx, `SELECT `+selectFields+` `+selectFrom+` WHERE s.artist = ANY($1) ORDER BY s.title, s.id`, names)
	if err != nil {
		return nil, fmt.Errorf("listando músicas do artista: %w", err)
	}
	defer rows.Close()
	return scanAll(rows)
}

// ListTitlesByArtist devolve os títulos (distintos) das músicas do artista,
// as mais pedidas primeiro — usado por artistcover.Resolver pra confirmar
// nas fontes externas que a capa encontrada é do artista certo.
func (s *Store) ListTitlesByArtist(ctx context.Context, artist string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT title FROM songs WHERE artist = $1 AND title <> ''
		GROUP BY title ORDER BY max(requests_count) DESC, title LIMIT 5`, artist)
	if err != nil {
		return nil, fmt.Errorf("listando títulos do artista: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListTopRequested retorna as músicas mais pedidas (requests_count > 0),
// ordenadas por contagem decrescente — usado no bloco "Top 10" da home.
func (s *Store) ListTopRequested(ctx context.Context, limit int) ([]models.Song, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.title, s.artist, s.album, s.path, `+cover.FallbackSQL+`,
		       s.time_slots, s.rotation, s.genre, s.allowed_in_general, s.requests_count, s.likes_count, s.created_at
		FROM songs s
		LEFT JOIN artist_covers ac ON ac.artist_name = s.artist
		WHERE s.requests_count > 0
		ORDER BY s.requests_count DESC, s.title ASC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("listando músicas mais pedidas: %w", err)
	}
	defer rows.Close()

	var out []models.Song
	for rows.Next() {
		var song models.Song
		if err := rows.Scan(&song.ID, &song.Title, &song.Artist, &song.Album, &song.Path, &song.Cover, &song.TimeSlots,
			&song.Rotation, &song.Genre, &song.AllowedInGeneral, &song.RequestsCount, &song.LikesCount, &song.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, song)
	}
	return out, rows.Err()
}

// Rotations devolve o degrau de rotação (config.RotationType) de cada id em
// `songIDs` — usado no bloco "Próximas", cuja fila não traz esse dado.
func (s *Store) Rotations(ctx context.Context, songIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(songIDs))
	if len(songIDs) == 0 {
		return out, nil
	}

	rows, err := s.pool.Query(ctx, `SELECT id, rotation FROM songs WHERE id = ANY($1)`, songIDs)
	if err != nil {
		return nil, fmt.Errorf("buscando rotações: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var rotation string
		if err := rows.Scan(&id, &rotation); err != nil {
			return nil, err
		}
		out[id] = rotation
	}
	return out, rows.Err()
}

// PlayCounts devolve, para cada id em `songIDs`, quantas vezes a música já
// tocou (queue_entries com status 'played') — usado na
// página da música e no admin. IDs sem nenhuma execução simplesmente não
// aparecem no mapa — trate ausência como zero.
func (s *Store) PlayCounts(ctx context.Context, songIDs []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(songIDs))
	if len(songIDs) == 0 {
		return out, nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT song_id, count(*) FROM queue_entries
		WHERE song_id = ANY($1) AND status = 'played'
		GROUP BY song_id`, songIDs)
	if err != nil {
		return nil, fmt.Errorf("contando execuções: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		out[id] = count
	}
	return out, rows.Err()
}

// LastPlayed devolve, para cada id em `songIDs`, quando começou a execução
// mais recente, em qualquer rádio e contando a que está no ar. IDs que nunca
// tocaram não aparecem no mapa.
func (s *Store) LastPlayed(ctx context.Context, songIDs []int64) (map[int64]time.Time, error) {
	out := make(map[int64]time.Time, len(songIDs))
	if len(songIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT song_id, max(started_at) FROM queue_entries
		WHERE song_id = ANY($1) AND status IN ('current', 'played') AND started_at IS NOT NULL
		GROUP BY song_id`, songIDs)
	if err != nil {
		return nil, fmt.Errorf("buscando últimas execuções: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// AdminListVersion resume tudo que aparece em /admin/musicas (dados das
// músicas e a faixa no ar de cada rádio): valor diferente = a lista mudou.
// Olhar o banco, em vez de avisar em cada ponto que grava em songs, pega
// também o que é gravado fora dos handlers (envios aprovados, votos, seed).
func (s *Store) AdminListVersion(ctx context.Context) (string, error) {
	var v string
	err := s.pool.QueryRow(ctx, `
		SELECT concat_ws('/',
			(SELECT concat(count(*), ':', sum(hashtextextended(
				ROW(id, title, artist, path, cover, genre, rotation, likes_count)::text, 0))) FROM songs),
			(SELECT string_agg(id::text, ',' ORDER BY id) FROM queue_entries WHERE status = 'current'))`).Scan(&v)
	if err != nil {
		return "", fmt.Errorf("verificando mudanças nas músicas: %w", err)
	}
	return v, nil
}

// ListArtists lista os nomes de artista do catálogo, os com mais músicas
// primeiro: entre grafias com o mesmo slug, a primeira da lista é a
// canônica (mesmo critério de mergeArtistCards).
func (s *Store) ListArtists(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT artist FROM songs GROUP BY artist ORDER BY count(*) DESC, artist`)
	if err != nil {
		return nil, fmt.Errorf("listando artistas: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListArtistsWithCovers é como ListArtists, mas já traz a capa mais recente
// e a contagem de músicas de cada artista — usado para os cards de /artistas.
// Grafias diferentes com a mesma URL viram um card só.
func (s *Store) ListArtistsWithCovers(ctx context.Context) ([]models.ArtistCard, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.artist,
		       COALESCE(ac.cover_path, (array_agg(s.cover ORDER BY s.created_at DESC))[1]),
		       count(*)
		FROM songs s
		LEFT JOIN artist_covers ac ON ac.artist_name = s.artist
		GROUP BY s.artist, ac.cover_path
		ORDER BY s.artist`)
	if err != nil {
		return nil, fmt.Errorf("listando artistas com capa: %w", err)
	}
	defer rows.Close()

	var out []models.ArtistCard
	for rows.Next() {
		var c models.ArtistCard
		if err := rows.Scan(&c.Name, &c.Cover, &c.SongCount); err != nil {
			return nil, err
		}
		if c.Cover == "" {
			c.Cover = cover.DefaultCover
		}
		out = append(out, c)
	}
	return mergeArtistCards(out), rows.Err()
}

// mergeArtistCards junta os cards de artistas com o mesmo slug, somando as
// músicas. Fica o nome (e a posição) da grafia com mais músicas — no empate,
// a primeira — e a capa dela, a não ser que só a outra tenha capa própria.
func mergeArtistCards(cards []models.ArtistCard) []models.ArtistCard {
	best := make(map[string]int, len(cards)) // slug -> índice da grafia canônica
	for i, c := range cards {
		key := slug.Make(c.Name)
		if j, ok := best[key]; !ok || c.SongCount > cards[j].SongCount {
			best[key] = i
		}
	}
	total := make(map[string]int, len(best))
	covers := make(map[string]string, len(best))
	for _, c := range cards {
		key := slug.Make(c.Name)
		total[key] += c.SongCount
		if covers[key] == "" && c.Cover != cover.DefaultCover {
			covers[key] = c.Cover
		}
	}
	out := make([]models.ArtistCard, 0, len(cards))
	for i, c := range cards {
		key := slug.Make(c.Name)
		if key == "" { // só símbolos: sem slug para comparar
			out = append(out, c)
			continue
		}
		if best[key] != i {
			continue
		}
		c.SongCount = total[key]
		if c.Cover == cover.DefaultCover && covers[key] != "" {
			c.Cover = covers[key]
		}
		out = append(out, c)
	}
	return out
}

// VoteResult é o estado de curtidas/descurtidas de uma música após um
// GetVotes ou um Vote — usado para renderizar o popover de hover do player.
type VoteResult struct {
	Likes    int
	Dislikes int
	UserVote int // -1, 0 ou 1: voto do IP que fez a requisição
	Rotation config.RotationType
}

// GetVotes retorna o placar atual de uma música e o voto (se houver) do IP
// informado — usado ao abrir o popover/painel de curtir no player.
func (s *Store) GetVotes(ctx context.Context, songID int64, voterIP string) (VoteResult, error) {
	var res VoteResult
	var rotationStr string
	err := s.pool.QueryRow(ctx, `SELECT likes_count, dislikes_count, rotation FROM songs WHERE id = $1`, songID).
		Scan(&res.Likes, &res.Dislikes, &rotationStr)
	if err != nil {
		return VoteResult{}, fmt.Errorf("buscando votos da música: %w", err)
	}
	res.Rotation = config.RotationType(rotationStr)

	err = s.pool.QueryRow(ctx, `SELECT vote FROM song_votes WHERE song_id = $1 AND voter_ip = $2`, songID, voterIP).Scan(&res.UserVote)
	if err != nil && err != pgx.ErrNoRows {
		return VoteResult{}, fmt.Errorf("buscando voto do visitante: %w", err)
	}
	return res, nil
}

// Vote registra (ou alterna) o voto de `voterIP` numa música: votar de novo
// com o mesmo valor remove o voto, votar com o valor oposto troca. A cada
// mudança, o saldo líquido de curtidas/descurtidas pode deslocar a rotação
// da música um degrau (ver rotation.ApplyVoteShift) — músicas mais curtidas
// tocam com mais frequência, mais descurtidas com menos, sempre respeitando
// as restrições de repetição de música/artista já aplicadas na fila.
func (s *Store) Vote(ctx context.Context, songID int64, voterIP string, vote int) (VoteResult, error) {
	if vote != 1 && vote != -1 {
		return VoteResult{}, fmt.Errorf("voto inválido: %d", vote)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return VoteResult{}, fmt.Errorf("votando: %w", err)
	}
	defer tx.Rollback(ctx)

	// Trava consultiva por (song_id, voter_ip): `SELECT ... FOR UPDATE`
	// abaixo não protege contra dois votos concorrentes do mesmo visitante
	// quando a linha ainda não existe (nada a travar), permitindo que ambas
	// as transações caiam no ramo de INSERT e uma delas viole a constraint
	// UNIQUE. A trava aqui serializa qualquer par de votos concorrentes do
	// mesmo visitante na mesma música, independente de a linha já existir.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, fmt.Sprintf("%d:%s", songID, voterIP)); err != nil {
		return VoteResult{}, fmt.Errorf("votando: %w", err)
	}

	var existing int
	err = tx.QueryRow(ctx, `SELECT vote FROM song_votes WHERE song_id = $1 AND voter_ip = $2 FOR UPDATE`, songID, voterIP).Scan(&existing)
	if err != nil && err != pgx.ErrNoRows {
		return VoteResult{}, fmt.Errorf("votando: %w", err)
	}

	likeDelta, dislikeDelta := 0, 0
	switch {
	case err == pgx.ErrNoRows:
		if _, err := tx.Exec(ctx, `INSERT INTO song_votes (song_id, voter_ip, vote) VALUES ($1, $2, $3)`, songID, voterIP, vote); err != nil {
			return VoteResult{}, fmt.Errorf("votando: %w", err)
		}
		if vote == 1 {
			likeDelta = 1
		} else {
			dislikeDelta = 1
		}
	case existing == vote:
		if _, err := tx.Exec(ctx, `DELETE FROM song_votes WHERE song_id = $1 AND voter_ip = $2`, songID, voterIP); err != nil {
			return VoteResult{}, fmt.Errorf("removendo voto: %w", err)
		}
		if vote == 1 {
			likeDelta = -1
		} else {
			dislikeDelta = -1
		}
		vote = 0 // sem voto após remover
	default:
		if _, err := tx.Exec(ctx, `UPDATE song_votes SET vote = $1, created_at = now() WHERE song_id = $2 AND voter_ip = $3`, vote, songID, voterIP); err != nil {
			return VoteResult{}, fmt.Errorf("trocando voto: %w", err)
		}
		if vote == 1 {
			likeDelta, dislikeDelta = 1, -1
		} else {
			likeDelta, dislikeDelta = -1, 1
		}
	}

	var rotationStr string
	var currentShift, likes, dislikes int
	err = tx.QueryRow(ctx, `
		UPDATE songs SET likes_count = likes_count + $1, dislikes_count = dislikes_count + $2
		WHERE id = $3
		RETURNING likes_count, dislikes_count, rotation, vote_shift`, likeDelta, dislikeDelta, songID).
		Scan(&likes, &dislikes, &rotationStr, &currentShift)
	if err != nil {
		return VoteResult{}, fmt.Errorf("atualizando placar: %w", err)
	}

	newRotation, newShift := rotation.ApplyVoteShift(config.RotationType(rotationStr), currentShift, likes, dislikes)
	if newRotation != config.RotationType(rotationStr) || newShift != currentShift {
		if _, err := tx.Exec(ctx, `UPDATE songs SET rotation = $1, vote_shift = $2 WHERE id = $3`, string(newRotation), newShift, songID); err != nil {
			return VoteResult{}, fmt.Errorf("ajustando rotação por votos: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return VoteResult{}, fmt.Errorf("votando: %w", err)
	}

	return VoteResult{Likes: likes, Dislikes: dislikes, UserVote: vote, Rotation: newRotation}, nil
}

// RenameArtist atualiza o nome do artista em todas as músicas dele —
// usado pelo admin a partir da página de detalhe do artista. Como essa
// página junta todas as grafias com a mesma URL, todas são renomeadas.
func (s *Store) RenameArtist(ctx context.Context, oldName, newName string) error {
	oldNames, err := s.artistVariants(ctx, oldName)
	if err != nil {
		return fmt.Errorf("renomeando artista: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("renomeando artista: %w", err)
	}
	defer tx.Rollback(ctx)

	for _, name := range oldNames {
		if name == newName {
			continue
		}
		if err := renameArtistTx(ctx, tx, name, newName); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("renomeando artista: %w", err)
	}
	return nil
}

func renameArtistTx(ctx context.Context, tx pgx.Tx, oldName, newName string) error {
	if _, err := tx.Exec(ctx, `UPDATE songs SET artist = $1 WHERE artist = $2`, newName, oldName); err != nil {
		return fmt.Errorf("renomeando artista: %w", err)
	}

	// Linha sem capa do nome novo (só tentativas da busca automática) dá
	// lugar à capa do nome antigo, se houver.
	if _, err := tx.Exec(ctx, `
		DELETE FROM artist_covers WHERE artist_name = $2 AND NOT is_manual AND COALESCE(cover_path, '') = ''
		AND EXISTS (SELECT 1 FROM artist_covers WHERE artist_name = $1 AND cover_path <> '')`, oldName, newName); err != nil {
		return fmt.Errorf("renomeando artista (capa): %w", err)
	}

	// artist_covers segue o mesmo nome livre de songs.artist (não há FK).
	// Se o nome novo já tinha uma linha própria, ela prevalece — descarta a
	// do nome antigo em vez de colidir na chave primária.
	if _, err := tx.Exec(ctx, `
		DELETE FROM artist_covers WHERE artist_name = $1
		AND EXISTS (SELECT 1 FROM artist_covers WHERE artist_name = $2)`, oldName, newName); err != nil {
		return fmt.Errorf("renomeando artista (capa): %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE artist_covers SET artist_name = $1 WHERE artist_name = $2`, newName, oldName); err != nil {
		return fmt.Errorf("renomeando artista (capa): %w", err)
	}

	// Os links/notícias em cache foram buscados com o nome antigo — com o
	// nome corrigido, o artista é confirmado de novo (ver internal/musicinfo).
	if _, err := tx.Exec(ctx, `DELETE FROM artist_info WHERE artist_name = $1`, oldName); err != nil {
		return fmt.Errorf("renomeando artista (informações): %w", err)
	}
	return nil
}

// AdminSortColumns mapeia as chaves de ordenação aceitas na tela de admin
// de músicas para a expressão SQL correspondente. Só chaves daqui chegam ao
// ORDER BY (nunca texto vindo da requisição).
var AdminSortColumns = map[string]string{
	"title":  "lower(s.title)",
	"artist": "lower(s.artist)",
	"genre":  "s.genre",
	"rotation": `CASE s.rotation WHEN 'inativo' THEN 0 WHEN 'ultraleve' THEN 1 WHEN 'leve' THEN 2
		WHEN 'normal' THEN 3 WHEN 'pesado' THEN 4 WHEN 'ultrapesada' THEN 5 ELSE 6 END`,
	"likes": "s.likes_count",
	"plays": "(SELECT count(*) FROM queue_entries q WHERE q.song_id = s.id AND q.status = 'played')",
	// Quem nunca tocou conta como a execução mais antiga possível.
	"played": `COALESCE((SELECT max(q.started_at) FROM queue_entries q
		WHERE q.song_id = s.id AND q.status IN ('current', 'played')), '-infinity')`,
	"created": "s.created_at",
}

// ListPaged é usado pela tela de administração de músicas. A busca ignora
// maiúsculas e acentos ("voce" encontra "Você"). limit <= 0
// significa "sem limite" (retorna todos os resultados a partir de offset).
// sort é uma chave de AdminSortColumns (inválida = "created"); desc inverte.
func (s *Store) ListPaged(ctx context.Context, query, sort string, desc bool, limit, offset int) ([]models.Song, error) {
	expr, ok := AdminSortColumns[sort]
	if !ok {
		expr = AdminSortColumns["created"]
	}
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+selectFields+` `+selectFrom+`
		WHERE $1 = '' OR unaccent(s.title) ILIKE unaccent('%' || $1 || '%') OR unaccent(s.artist) ILIKE unaccent('%' || $1 || '%')
		ORDER BY `+expr+` `+dir+`, s.id `+dir+` LIMIT NULLIF($2, 0) OFFSET $3`, query, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("listando músicas (admin): %w", err)
	}
	defer rows.Close()
	return scanAll(rows)
}

// CountFiltered conta as músicas que combinam com o mesmo filtro usado em
// ListPaged — usado para calcular o total de páginas na tela de admin.
func (s *Store) CountFiltered(ctx context.Context, query string) (int, error) {
	var total int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM songs
		WHERE $1 = '' OR unaccent(title) ILIKE unaccent('%' || $1 || '%') OR unaccent(artist) ILIKE unaccent('%' || $1 || '%')`, query).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("contando músicas (admin): %w", err)
	}
	return total, nil
}

func scanAll(rows pgx.Rows) ([]models.Song, error) {
	var out []models.Song
	for rows.Next() {
		s, err := scanSong(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// syncVoteShift alinha vote_shift ao saldo de votos atual (mesma divisão
// com piso de rotation.ApplyVoteShift). Deve rodar ANTES de o admin trocar a
// rotação, na mesma transação: a rotação escolhida vira o novo ponto de
// partida e só votos futuros a deslocam. Não faz nada se ela não mudou.
func syncVoteShift(ctx context.Context, tx pgx.Tx, id int64, newRotation string) error {
	_, err := tx.Exec(ctx, `
		UPDATE songs SET vote_shift = floor((likes_count - dislikes_count)::numeric / $1::int)::int
		WHERE id = $2 AND rotation <> $3`, config.VoteRotationThreshold, id, newRotation)
	if err != nil {
		return fmt.Errorf("alinhando votos à rotação: %w", err)
	}
	return nil
}

type UpdateInput struct {
	Title            string
	Artist           string
	Genre            string
	Rotation         string
	TimeSlots        int
	AllowedInGeneral bool
	Path             string
}

func (s *Store) Update(ctx context.Context, id int64, in UpdateInput) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("atualizando música: %w", err)
	}
	defer tx.Rollback(ctx)

	var oldArtist string
	if err := tx.QueryRow(ctx, `SELECT artist FROM songs WHERE id = $1 FOR UPDATE`, id).Scan(&oldArtist); err != nil {
		return fmt.Errorf("atualizando música: %w", err)
	}
	if err := syncVoteShift(ctx, tx, id, in.Rotation); err != nil {
		return fmt.Errorf("atualizando música: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE songs SET title = $1, artist = $2, genre = $3, rotation = $4, time_slots = $5, allowed_in_general = $6, path = $7
		WHERE id = $8`, in.Title, in.Artist, in.Genre, in.Rotation, in.TimeSlots, in.AllowedInGeneral, in.Path, id); err != nil {
		return fmt.Errorf("atualizando música: %w", err)
	}
	if err := carryArtistCover(ctx, tx, oldArtist, in.Artist); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("atualizando música: %w", err)
	}
	return nil
}

// carryArtistCover leva a capa do artista (artist_covers, ligada só pelo
// nome livre de songs.artist) para o nome novo quando a edição de uma
// música troca o artista dela — sem isso, corrigir "Fulano e Beltrano" para
// "Fulano & Beltrano" fazia a música cair no logotipo padrão. Deve rodar na
// mesma transação, depois do UPDATE em songs. Não faz nada se o nome novo
// já tem capa própria. Se o nome antigo ficou sem músicas, a linha é
// movida (mesmo efeito de RenameArtist); senão é copiada, e os dois nomes
// passam a apontar para o mesmo arquivo.
func carryArtistCover(ctx context.Context, tx pgx.Tx, oldName, newName string) error {
	if oldName == newName {
		return nil
	}
	var newHasCover bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM artist_covers WHERE artist_name = $1 AND cover_path IS NOT NULL AND cover_path <> '')`,
		newName).Scan(&newHasCover); err != nil {
		return fmt.Errorf("levando capa do artista: %w", err)
	}
	if newHasCover {
		return nil
	}
	var oldHasCover, oldHasSongs bool
	if err := tx.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM artist_covers WHERE artist_name = $1 AND cover_path IS NOT NULL AND cover_path <> ''),
			EXISTS (SELECT 1 FROM songs WHERE artist = $1)`, oldName).Scan(&oldHasCover, &oldHasSongs); err != nil {
		return fmt.Errorf("levando capa do artista: %w", err)
	}
	if !oldHasCover {
		return nil
	}
	// Linha sem capa do nome novo (só tentativas da busca automática) dá
	// lugar à capa herdada.
	if _, err := tx.Exec(ctx, `DELETE FROM artist_covers WHERE artist_name = $1`, newName); err != nil {
		return fmt.Errorf("levando capa do artista: %w", err)
	}
	if !oldHasSongs {
		if _, err := tx.Exec(ctx, `UPDATE artist_covers SET artist_name = $1, updated_at = now() WHERE artist_name = $2`, newName, oldName); err != nil {
			return fmt.Errorf("levando capa do artista: %w", err)
		}
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO artist_covers (artist_name, cover_path, source, is_manual, attempts, last_attempt_at)
		SELECT $1, cover_path, source, is_manual, attempts, last_attempt_at
		FROM artist_covers WHERE artist_name = $2`, newName, oldName); err != nil {
		return fmt.Errorf("levando capa do artista: %w", err)
	}
	return nil
}

// InlineFields são as colunas que o admin pode alterar uma a uma direto na
// tabela de /admin/musicas (ver UpdateField). O nome da coluna vem sempre
// deste mapa, nunca da requisição, então pode ir direto no SQL.
var InlineFields = map[string]string{
	"title":    "title",
	"artist":   "artist",
	"genre":    "genre",
	"rotation": "rotation",
}

// UpdateField altera só uma coluna da música (ver InlineFields). Diferente
// de Update, não reescreve as demais colunas: duas edições simultâneas em
// campos diferentes da mesma música não se sobrescrevem.
func (s *Store) UpdateField(ctx context.Context, id int64, field, value string) error {
	col, ok := InlineFields[field]
	if !ok {
		return fmt.Errorf("campo inválido: %q", field)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("atualizando %s da música: %w", field, err)
	}
	defer tx.Rollback(ctx)

	var oldArtist string
	if err := tx.QueryRow(ctx, `SELECT artist FROM songs WHERE id = $1 FOR UPDATE`, id).Scan(&oldArtist); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}
		return fmt.Errorf("atualizando %s da música: %w", field, err)
	}
	if col == "rotation" {
		if err := syncVoteShift(ctx, tx, id, value); err != nil {
			return fmt.Errorf("atualizando %s da música: %w", field, err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE songs SET `+col+` = $1 WHERE id = $2`, value, id); err != nil {
		return fmt.Errorf("atualizando %s da música: %w", field, err)
	}
	if col == "artist" {
		if err := carryArtistCover(ctx, tx, oldArtist, value); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("atualizando %s da música: %w", field, err)
	}
	return nil
}

func (s *Store) UpdateCover(ctx context.Context, id int64, cover string) error {
	_, err := s.pool.Exec(ctx, `UPDATE songs SET cover = $1 WHERE id = $2`, cover, id)
	return err
}

// Delete apaga a música — `requests`/`queue_entries` têm ON DELETE CASCADE.
func (s *Store) Delete(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM songs WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("apagando música: %w", err)
	}
	return nil
}

type CreateInput struct {
	Title     string
	Artist    string
	Album     *string
	Path      string
	Cover     string
	TimeSlots int
	Rotation  string
	Genre     string
}

// Create insere uma música nova; usado pelo seed e pelos envios aprovados.
// Idempotente por `path` (ON CONFLICT DO NOTHING) — pode rodar em todo boot
// sem duplicar. Se o artista já está no catálogo com outra grafia de mesma
// URL ("Cezar" x "Cézar"), a música entra com o nome já cadastrado.
func (s *Store) Create(ctx context.Context, in CreateInput) (int64, bool, error) {
	names, err := s.artistVariants(ctx, in.Artist)
	if err != nil {
		return 0, false, fmt.Errorf("inserindo música: %w", err)
	}
	if len(names) > 0 {
		in.Artist = names[0]
	}
	var id int64
	err = s.pool.QueryRow(ctx, `
		INSERT INTO songs (title, artist, album, path, cover, time_slots, rotation, genre)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (path) DO NOTHING
		RETURNING id`, in.Title, in.Artist, in.Album, in.Path, in.Cover, in.TimeSlots, in.Rotation, in.Genre).Scan(&id)
	if err == pgx.ErrNoRows {
		return 0, false, nil // já existia (ON CONFLICT DO NOTHING não retorna linha)
	}
	if err != nil {
		return 0, false, fmt.Errorf("inserindo música: %w", err)
	}
	return id, true, nil
}
