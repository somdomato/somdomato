-- Instalações do aplicativo (PWA), uma linha por visitante (cookie sdm_vid):
-- reabrir ou reinstalar no mesmo navegador não conta de novo. Usado pelo
-- painel /admin/estatisticas.
CREATE TABLE pwa_installs (
    visitor_id TEXT PRIMARY KEY,
    platform   TEXT NOT NULL CHECK (platform IN ('android', 'ios', 'desktop')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX pwa_installs_created_idx ON pwa_installs (created_at);
