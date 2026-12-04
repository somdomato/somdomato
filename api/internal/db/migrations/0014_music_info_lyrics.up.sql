-- Links externos (site oficial, Wikipedia, YouTube) e notícias mostrados nas
-- páginas de artista e de música — ver internal/musicinfo. É só cache: as
-- informações vêm de fontes verificadas (MusicBrainz confirmado pelas
-- músicas do acervo -> relações oficiais -> Wikidata) e de buscas de
-- notícias filtradas, e são renovadas quando *_expires_at vence.
CREATE TABLE artist_info (
    artist_name      TEXT PRIMARY KEY,
    mbid             TEXT NOT NULL DEFAULT '',
    wikidata_id      TEXT NOT NULL DEFAULT '',
    official_url     TEXT NOT NULL DEFAULT '',
    wikipedia_url    TEXT NOT NULL DEFAULT '',
    youtube_url      TEXT NOT NULL DEFAULT '',
    links_expires_at TIMESTAMPTZ,
    news             JSONB NOT NULL DEFAULT '[]',
    news_expires_at  TIMESTAMPTZ,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- resolved_title/resolved_artist guardam com qual título/artista os links
-- foram buscados: se o admin corrigir a música, o cache deixa de valer.
CREATE TABLE song_info (
    song_id          BIGINT PRIMARY KEY REFERENCES songs (id) ON DELETE CASCADE,
    resolved_title   TEXT NOT NULL,
    resolved_artist  TEXT NOT NULL,
    mbid             TEXT NOT NULL DEFAULT '',
    wikidata_id      TEXT NOT NULL DEFAULT '',
    official_url     TEXT NOT NULL DEFAULT '',
    wikipedia_url    TEXT NOT NULL DEFAULT '',
    youtube_url      TEXT NOT NULL DEFAULT '',
    links_expires_at TIMESTAMPTZ,
    news             JSONB NOT NULL DEFAULT '[]',
    news_expires_at  TIMESTAMPTZ,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Letras das músicas (preparação): a página da música já lê desta tabela,
-- mas ainda não existe forma de preenchê-la (nem painel, nem busca
-- automática) — ver internal/lyrics.
CREATE TABLE song_lyrics (
    song_id    BIGINT PRIMARY KEY REFERENCES songs (id) ON DELETE CASCADE,
    lyrics     TEXT NOT NULL CHECK (btrim(lyrics) <> ''),
    -- Letra sincronizada opcional (formato LRC, "[mm:ss.xx] verso"), para
    -- acompanhar a música tocando na rádio no futuro.
    synced_lrc TEXT NOT NULL DEFAULT '',
    language   TEXT NOT NULL DEFAULT '',
    source     TEXT NOT NULL DEFAULT '',
    source_url TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
