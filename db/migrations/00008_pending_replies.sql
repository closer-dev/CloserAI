-- +goose Up
CREATE TABLE pending_replies (
    quoted_answer text NOT NULL DEFAULT '',
    message_id bigint PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE
);
CREATE INDEX pending_replies_conversation ON pending_replies(conversation_id, message_id);

-- +goose Down
DROP TABLE pending_replies;
