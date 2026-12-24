-- Quem tinha os dois volta a ter só o e-mail; a conta do chat fica Ouvinte.
UPDATE users SET account = NULL WHERE email IS NOT NULL;
ALTER TABLE users DROP CONSTRAINT users_login_check;
ALTER TABLE users ADD CONSTRAINT users_login_check CHECK ((email IS NULL) <> (account IS NULL));
