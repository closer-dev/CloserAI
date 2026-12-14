-- +goose Up
-- A fence is committed BEFORE calling Telegram, on a separate connection.
-- No FK to conversations: the dispatch transaction already holds FOR UPDATE
-- on that row. The message FK allows automatic cleanup with conversation data.
CREATE TABLE reply_delivery_attempts (
    message_id bigint PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    completed boolean NOT NULL DEFAULT false,
    reconciled boolean NOT NULL DEFAULT false,
    started_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reply_delivery_attempts_unresolved ON reply_delivery_attempts(started_at) WHERE NOT completed;

-- +goose Down
DROP TABLE reply_delivery_attempts;
