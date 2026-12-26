-- +goose Up
-- Explicit provisioning for a managed installation does not impersonate a dashboard user.
ALTER TABLE support_routes ALTER COLUMN approved_by DROP NOT NULL,
 ADD COLUMN provisioned_in text,
 ADD CONSTRAINT route_approval CHECK (
   (approved_by IS NOT NULL AND provisioned_in IS NULL) OR
   (approved_by IS NULL AND provisioned_in IS NOT NULL AND provisioned_in ~ '^[0-9a-f]{40}$')
 );

CREATE TABLE support_tickets (
 number bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
 conversation_id uuid REFERENCES conversations ON DELETE SET NULL,
 title text NOT NULL, details text NOT NULL, category text NOT NULL,
 priority text NOT NULL CHECK(priority IN ('normal','high','urgent')),
 state text NOT NULL DEFAULT 'new' CHECK(state IN ('new','working','waiting','resolved','closed')),
 author uuid REFERENCES users ON DELETE SET NULL,
 assignee uuid REFERENCES users ON DELETE SET NULL, due_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), version int NOT NULL DEFAULT 1
);
CREATE INDEX tickets_desk ON support_tickets(bot_id,number DESC);
CREATE INDEX tickets_chat ON support_tickets(conversation_id);
CREATE TABLE support_ticket_events (
 ticket bigint REFERENCES support_tickets ON DELETE CASCADE, version int NOT NULL, actor uuid REFERENCES users ON DELETE SET NULL,
 state text NOT NULL, assignee uuid REFERENCES users ON DELETE SET NULL, priority text NOT NULL, due_at timestamptz,
 note text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(ticket,version)
);
CREATE TABLE support_automation (
 bot_id uuid PRIMARY KEY REFERENCES bots ON DELETE CASCADE, learning boolean NOT NULL DEFAULT true, alerts boolean NOT NULL DEFAULT false,
 since timestamptz NOT NULL DEFAULT now(), learned_at timestamptz, probed_at timestamptz
);
INSERT INTO support_automation(bot_id) SELECT id FROM bots;
CREATE TABLE support_signals (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE, kind text NOT NULL, body text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX signals_bot ON support_signals(bot_id,id DESC);
CREATE TABLE support_faq (
 bot_id uuid REFERENCES bots ON DELETE CASCADE, topic text, question text NOT NULL, answer text NOT NULL, votes int NOT NULL,
 state text NOT NULL CHECK(state IN ('active','withdrawn','conflict')), published_at timestamptz NOT NULL DEFAULT now(),
 removed_at timestamptz, PRIMARY KEY(bot_id,topic)
);
CREATE TABLE support_votes (
 bot_id uuid REFERENCES bots ON DELETE CASCADE, topic text, customer_id uuid REFERENCES customers ON DELETE CASCADE,
 answer text NOT NULL, answered_at timestamptz NOT NULL, PRIMARY KEY(bot_id,topic,customer_id)
);
CREATE INDEX support_operator_recent ON messages(created_at,id) WHERE sender='operator';
CREATE INDEX customer_conversation_history ON conversations(bot_id,customer_id,last_message_at DESC,id);
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Keep customer tickets and publication history. Roll back the binary.'; END $$;
-- +goose StatementEnd
