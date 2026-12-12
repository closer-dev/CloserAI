-- +goose Up
CREATE TABLE support_orders (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    reference text NOT NULL, status text NOT NULL, tracking text NOT NULL DEFAULT '', expected text NOT NULL DEFAULT '',
    revision bigint NOT NULL CHECK (revision>0), customer_id uuid REFERENCES customers ON DELETE SET NULL,
    UNIQUE(bot_id,reference)
);
CREATE TABLE support_claims (
    digest bytea PRIMARY KEY, bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    staff_id uuid REFERENCES users ON DELETE CASCADE, order_id uuid REFERENCES support_orders ON DELETE CASCADE,
    expires_at timestamptz NOT NULL, CHECK(num_nonnulls(staff_id,order_id)=1)
);
CREATE TABLE support_staff (
    bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE, user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    chat_id bigint NOT NULL, PRIMARY KEY(bot_id,user_id), UNIQUE(bot_id,chat_id)
);
CREATE TABLE support_handoffs (
    conversation_id uuid PRIMARY KEY REFERENCES conversations ON DELETE CASCADE,
    started_at timestamptz NOT NULL DEFAULT clock_timestamp(), due_at timestamptz NOT NULL,
    question text NOT NULL, note text NOT NULL
);
CREATE TABLE support_desk_settings (
    bot_id uuid PRIMARY KEY REFERENCES bots ON DELETE CASCADE, remind_minutes integer NOT NULL CHECK (remind_minutes BETWEEN 1 AND 1440)
);
CREATE TABLE support_gap_topics (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    title text NOT NULL, embedding vector(1024), document_id uuid REFERENCES documents ON DELETE SET NULL, approved_answer text
);
CREATE TABLE support_gaps (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE, message_id bigint UNIQUE REFERENCES messages ON DELETE CASCADE,
    example text NOT NULL, topic_id uuid REFERENCES support_gap_topics ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX support_gaps_topic_idx ON support_gaps(topic_id);
-- +goose Down
DROP TABLE support_gaps,support_gap_topics,support_desk_settings,support_handoffs,support_staff,support_claims,support_orders;
