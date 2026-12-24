-- Pessoas do chat com papel no painel: a senha é a da conta no Ergo, então a
-- linha tem account no lugar de e-mail e password_hash vazio. Quem não tem
-- linha aqui é Ouvinte (ver auth.Store.People).
ALTER TABLE users ALTER COLUMN email DROP NOT NULL;
ALTER TABLE users ADD COLUMN account TEXT UNIQUE REFERENCES members (account);
ALTER TABLE users ADD CONSTRAINT users_login_check CHECK ((email IS NULL) <> (account IS NULL));
