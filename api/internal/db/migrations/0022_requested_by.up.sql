-- Quem pediu a música (conta do chat, já autenticada no site), para o bot do
-- chat anunciar. '' = visitante sem conta, ou pedido feito pelo próprio bot.
ALTER TABLE requests ADD COLUMN requested_by TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_entries ADD COLUMN requested_by TEXT NOT NULL DEFAULT '';
