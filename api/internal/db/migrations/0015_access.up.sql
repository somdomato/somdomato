-- Relatório de acessos (/admin/estatisticas): uma linha por sessão, tanto de
-- visita ao site (kind = 'site') quanto de escuta da rádio (kind = 'stream').
-- Ver internal/access.
CREATE TABLE access_sessions (
    id           BIGSERIAL PRIMARY KEY,
    kind         TEXT NOT NULL CHECK (kind IN ('site', 'stream')),
    -- site: cookie anônimo sdm_vid; stream: "<rádio>#<id do cliente no Icecast>"
    client_key   TEXT NOT NULL,
    -- site: o cliente já devolveu o cookie (robôs nunca devolvem)
    confirmed    BOOLEAN NOT NULL DEFAULT false,
    ip           INET NOT NULL,
    user_agent   TEXT NOT NULL DEFAULT '',
    browser      TEXT NOT NULL DEFAULT '',
    os           TEXT NOT NULL DEFAULT '',
    country_code TEXT NOT NULL DEFAULT '',
    country      TEXT NOT NULL DEFAULT '',
    region_code  TEXT NOT NULL DEFAULT '', -- ISO 3166-2, ex.: BR-SP
    region       TEXT NOT NULL DEFAULT '',
    city         TEXT NOT NULL DEFAULT '',
    target       TEXT NOT NULL DEFAULT '', -- última página ou rádio
    hits         INTEGER NOT NULL DEFAULT 0,
    started_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX access_sessions_kind_seen_idx ON access_sessions (kind, last_seen_at DESC, id DESC);
CREATE INDEX access_sessions_ip_idx ON access_sessions (ip, kind, last_seen_at);

CREATE TABLE access_bans (
    id         BIGSERIAL PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('ip', 'range', 'region')),
    value      TEXT NOT NULL, -- IP | CIDR ou início-fim | BR ou BR-SP
    label      TEXT NOT NULL DEFAULT '',
    ban_site   BOOLEAN NOT NULL,
    ban_stream BOOLEAN NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, value),
    CHECK (ban_site OR ban_stream)
);

INSERT INTO role_permissions (role, permission) VALUES
    ('admin', 'bans:manage'),
    ('super_admin', 'bans:manage');
