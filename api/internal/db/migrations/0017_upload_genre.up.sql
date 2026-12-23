-- Categoria do envio. genre passa a valer desde o envio (antes só era
-- gravada na aprovação); genre_source diz de onde veio:
--   manual  -> escolhida por uma pessoa; a IA não altera
--   catalog -> deduzida das músicas do artista que já estão na rádio
--   ai      -> decidida pela IA na avaliação
--   default -> nada soube dizer; caiu na categoria padrão
-- NULL em ambas = ainda sem categoria.
ALTER TABLE uploads RENAME COLUMN ai_genre TO genre;
ALTER TABLE uploads ADD COLUMN genre_source TEXT;

-- Cota da Groq (ver internal/groqeval/quota.go). Fica no banco para que
-- reiniciar o servidor não zere o espaçamento nem o teto diário.
CREATE TABLE groq_calls (
    id        BIGSERIAL PRIMARY KEY,
    called_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX groq_calls_called_at_idx ON groq_calls (called_at);

CREATE TABLE groq_pause (
    id           BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    paused_until TIMESTAMPTZ NOT NULL
);
