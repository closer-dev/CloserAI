-- +goose Up
ALTER TABLE support_policy_checks ADD COLUMN state text NOT NULL DEFAULT 'queued'
    CHECK (state IN ('queued','running','failed','done'));
ALTER TABLE support_policy_checks ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
UPDATE support_policy_checks SET state='done' WHERE before_answer IS NOT NULL AND after_answer IS NOT NULL;
INSERT INTO support_handoffs(conversation_id,started_at,due_at,question,note)
SELECT c.id,c.last_message_at,c.last_message_at+make_interval(mins=>coalesce(d.remind_minutes,10)),
       coalesce((SELECT left(text,900) FROM messages WHERE conversation_id=c.id AND sender='customer' AND left(text,1)<>'/' ORDER BY id DESC LIMIT 1),'Клиент ожидает специалиста'),
       'Перенесено из действующей очереди'
FROM conversations c LEFT JOIN support_desk_settings d ON d.bot_id=c.bot_id
WHERE c.status='waiting_operator' ON CONFLICT DO NOTHING;

CREATE TABLE support_speech_cache (
    bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE, chat_id bigint NOT NULL,
    message_id bigint NOT NULL, lease uuid NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(), transcript text,
    PRIMARY KEY(bot_id,chat_id,message_id)
);
-- +goose Down
DROP TABLE support_speech_cache;
ALTER TABLE support_policy_checks DROP COLUMN updated_at, DROP COLUMN state;
