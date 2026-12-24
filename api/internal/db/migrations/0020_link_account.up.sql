-- Uma pessoa, uma linha: quem entra no painel com e-mail pode ligar a própria
-- conta do chat, e as duas formas de entrar levam ao mesmo usuário e papel.
ALTER TABLE users DROP CONSTRAINT users_login_check;
ALTER TABLE users ADD CONSTRAINT users_login_check CHECK (email IS NOT NULL OR account IS NOT NULL);
