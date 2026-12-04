package musicinfo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// cached é uma linha de artist_info ou song_info.
type cached struct {
	Links
	LinksExpires *time.Time
	News         []NewsItem
	NewsExpires  *time.Time
	// ResolvedTitle/ResolvedArtist só existem em song_info.
	ResolvedTitle  string
	ResolvedArtist string
}

func (c *cached) linksStale(now time.Time) bool {
	return c == nil || c.LinksExpires == nil || now.After(*c.LinksExpires)
}

func (c *cached) newsStale(now time.Time) bool {
	return c == nil || c.NewsExpires == nil || now.After(*c.NewsExpires)
}

type store struct {
	pool *pgxpool.Pool
}

const cachedCols = `mbid, wikidata_id, official_url, wikipedia_url, youtube_url, links_expires_at, news, news_expires_at`

func scanCached(row pgx.Row, extra ...any) (*cached, error) {
	var c cached
	var news []byte
	dest := append([]any{&c.MBID, &c.WikidataID, &c.Official, &c.Wikipedia, &c.YouTube, &c.LinksExpires, &news, &c.NewsExpires}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if len(news) > 0 {
		_ = json.Unmarshal(news, &c.News)
	}
	return &c, nil
}

func (s *store) getArtist(ctx context.Context, artist string) (*cached, error) {
	c, err := scanCached(s.pool.QueryRow(ctx, `SELECT `+cachedCols+` FROM artist_info WHERE artist_name = $1`, artist))
	if err != nil {
		return nil, fmt.Errorf("lendo artist_info: %w", err)
	}
	return c, nil
}

func (s *store) getSong(ctx context.Context, songID int64) (*cached, error) {
	var title, artist string
	c, err := scanCached(s.pool.QueryRow(ctx, `SELECT `+cachedCols+`, resolved_title, resolved_artist FROM song_info WHERE song_id = $1`, songID), &title, &artist)
	if err != nil {
		return nil, fmt.Errorf("lendo song_info: %w", err)
	}
	if c != nil {
		c.ResolvedTitle, c.ResolvedArtist = title, artist
	}
	return c, nil
}

func newsJSON(c *cached) []byte {
	if c.News == nil {
		return []byte("[]")
	}
	b, err := json.Marshal(c.News)
	if err != nil {
		return []byte("[]")
	}
	return b
}

func (s *store) putArtist(ctx context.Context, artist string, c *cached) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO artist_info (artist_name, `+cachedCols+`, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
		ON CONFLICT (artist_name) DO UPDATE SET
			mbid = $2, wikidata_id = $3, official_url = $4, wikipedia_url = $5, youtube_url = $6,
			links_expires_at = $7, news = $8, news_expires_at = $9, updated_at = now()`,
		artist, c.MBID, c.WikidataID, c.Official, c.Wikipedia, c.YouTube, c.LinksExpires, newsJSON(c), c.NewsExpires)
	if err != nil {
		return fmt.Errorf("gravando artist_info: %w", err)
	}
	return nil
}

func (s *store) putSong(ctx context.Context, songID int64, c *cached) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO song_info (song_id, resolved_title, resolved_artist, `+cachedCols+`, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now())
		ON CONFLICT (song_id) DO UPDATE SET
			resolved_title = $2, resolved_artist = $3,
			mbid = $4, wikidata_id = $5, official_url = $6, wikipedia_url = $7, youtube_url = $8,
			links_expires_at = $9, news = $10, news_expires_at = $11, updated_at = now()`,
		songID, c.ResolvedTitle, c.ResolvedArtist,
		c.MBID, c.WikidataID, c.Official, c.Wikipedia, c.YouTube, c.LinksExpires, newsJSON(c), c.NewsExpires)
	if err != nil {
		return fmt.Errorf("gravando song_info: %w", err)
	}
	return nil
}
