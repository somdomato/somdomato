-- Banimento por agente (trecho do User-Agent). Ver internal/access/bans.go.
ALTER TABLE access_bans DROP CONSTRAINT access_bans_kind_check;
ALTER TABLE access_bans ADD CONSTRAINT access_bans_kind_check CHECK (kind IN ('ip', 'range', 'region', 'agent'));
