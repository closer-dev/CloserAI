-- +goose Up
ALTER TABLE messages ADD COLUMN attachment boolean NOT NULL DEFAULT false;
CREATE TABLE received_telegram_messages (
    bot_id uuid NOT NULL REFERENCES bots (id) ON DELETE CASCADE,
    chat_id bigint NOT NULL,
    message_id bigint NOT NULL,
    PRIMARY KEY (bot_id, chat_id, message_id)
);
INSERT INTO received_telegram_messages (bot_id, chat_id, message_id)
SELECT c.bot_id, cu.tg_user_id, m.tg_message_id
FROM messages m
JOIN conversations c ON c.id = m.conversation_id
JOIN customers cu ON cu.id = c.customer_id
WHERE m.sender = 'customer' AND m.tg_message_id IS NOT NULL
ON CONFLICT DO NOTHING;
CREATE INDEX conversations_inactivity_idx ON conversations (last_message_at)
    WHERE status <> 'closed';

-- +goose Down
DROP INDEX conversations_inactivity_idx;
DROP TABLE received_telegram_messages;
ALTER TABLE messages DROP COLUMN attachment;
