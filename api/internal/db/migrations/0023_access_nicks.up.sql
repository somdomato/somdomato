-- Apelidos usados no chat por cada visitante do site, do mais antigo ao mais
-- recente (ver POST /track/nick). Quem informa é o webchat, no navegador.
ALTER TABLE access_sessions ADD COLUMN nicks TEXT[] NOT NULL DEFAULT '{}';
CREATE INDEX access_sessions_visitor_idx ON access_sessions (client_key, last_seen_at DESC) WHERE kind = 'site';
