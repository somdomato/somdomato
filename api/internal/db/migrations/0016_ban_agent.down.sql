DELETE FROM access_bans WHERE kind = 'agent';
ALTER TABLE access_bans DROP CONSTRAINT access_bans_kind_check;
ALTER TABLE access_bans ADD CONSTRAINT access_bans_kind_check CHECK (kind IN ('ip', 'range', 'region'));
