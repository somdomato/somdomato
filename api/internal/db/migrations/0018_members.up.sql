-- Ouvintes que entraram no site com a conta do chat. A senha fica só no Ergo;
-- aqui vai apenas o que ele não guarda. account = nome em minúsculas.
CREATE TABLE members (
    account    TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    avatar     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
