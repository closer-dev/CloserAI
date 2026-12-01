-- +goose Up
ALTER TABLE bots ADD CONSTRAINT bots_tenant_id_id_key UNIQUE (tenant_id, id);
ALTER TABLE documents
    ADD COLUMN published boolean NOT NULL DEFAULT false,
    ADD COLUMN telegram_bot_id uuid,
    ADD COLUMN telegram_user_id bigint,
    ADD COLUMN telegram_message_id bigint,
    ADD CONSTRAINT documents_telegram_bot_fkey FOREIGN KEY (tenant_id, telegram_bot_id)
        REFERENCES bots (tenant_id, id) ON DELETE CASCADE,
    ADD CONSTRAINT documents_telegram_scope_check CHECK (
        (telegram_bot_id IS NULL AND telegram_user_id IS NULL AND telegram_message_id IS NULL)
        OR
        (telegram_bot_id IS NOT NULL AND telegram_user_id IS NOT NULL AND telegram_user_id > 0
            AND telegram_message_id IS NOT NULL AND telegram_message_id > 0 AND NOT published)
    );
CREATE UNIQUE INDEX documents_telegram_delivery_idx
    ON documents (telegram_bot_id, telegram_user_id, telegram_message_id) WHERE telegram_bot_id IS NOT NULL;

-- +goose Down
DROP INDEX documents_telegram_delivery_idx;
ALTER TABLE documents
    DROP CONSTRAINT documents_telegram_scope_check,
    DROP CONSTRAINT documents_telegram_bot_fkey,
    DROP COLUMN telegram_message_id,
    DROP COLUMN telegram_user_id,
    DROP COLUMN telegram_bot_id,
    DROP COLUMN published;
ALTER TABLE bots DROP CONSTRAINT bots_tenant_id_id_key;
