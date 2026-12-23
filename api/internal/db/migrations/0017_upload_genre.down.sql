DROP TABLE IF EXISTS groq_pause;
DROP TABLE IF EXISTS groq_calls;
ALTER TABLE uploads DROP COLUMN genre_source;
ALTER TABLE uploads RENAME COLUMN genre TO ai_genre;
