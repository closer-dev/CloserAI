-- +goose Up
ALTER TABLE model_attempts ADD COLUMN fallback_reason text;
CREATE TABLE support_routes (
 bot_id uuid PRIMARY KEY REFERENCES bots ON DELETE CASCADE,
 profile text NOT NULL, approved_by uuid NOT NULL REFERENCES users ON DELETE CASCADE
);
CREATE TABLE support_checks (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE, kind text NOT NULL,
 outcome text NOT NULL, elapsed_ms bigint NOT NULL, checked_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX support_checks_recent ON support_checks(bot_id,checked_at DESC);

CREATE TABLE support_followups (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 conversation_id uuid NOT NULL REFERENCES conversations ON DELETE CASCADE,
 assignee uuid REFERENCES users ON DELETE SET NULL, description text NOT NULL,
 due_at timestamptz NOT NULL, done_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX followups_pending ON support_followups(due_at) WHERE done_at IS NULL;
CREATE INDEX followups_chat ON support_followups(conversation_id);
ALTER TABLE return_requests ADD COLUMN stage text NOT NULL DEFAULT 'new',
 ADD COLUMN responsible uuid REFERENCES users ON DELETE SET NULL, ADD COLUMN due_at timestamptz;
CREATE TABLE return_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, number bigint REFERENCES return_requests ON DELETE CASCADE,
 actor uuid REFERENCES users ON DELETE SET NULL, stage text NOT NULL, note text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX return_timeline ON return_events(number,id);
CREATE TABLE support_assists (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), conversation_id uuid NOT NULL REFERENCES conversations ON DELETE CASCADE,
 actor uuid REFERENCES users ON DELETE SET NULL, message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
 created_at timestamptz NOT NULL DEFAULT now(), decision text CHECK(decision IN ('accepted','edited','declined')), decided_at timestamptz
);
CREATE INDEX support_assists_chat ON support_assists(conversation_id);

CREATE TABLE support_flows (
 bot_id uuid REFERENCES bots ON DELETE CASCADE, version integer NOT NULL,
 rules jsonb NOT NULL, published_by uuid REFERENCES users ON DELETE SET NULL,
 published_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(bot_id,version)
);
CREATE TABLE support_widgets (
 bot_id uuid PRIMARY KEY REFERENCES bots ON DELETE CASCADE,
 public_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid()
);
CREATE SEQUENCE site_customer_seq START WITH 5000000000000000;
CREATE TABLE support_visitors (
 conversation_id uuid PRIMARY KEY REFERENCES conversations ON DELETE CASCADE,
 public_id uuid NOT NULL REFERENCES support_widgets(public_id) ON DELETE CASCADE,
 ticket bytea UNIQUE NOT NULL, expires_at timestamptz NOT NULL
);
ALTER TABLE support_data_tools ADD COLUMN selected integer[], ADD COLUMN staff_visible boolean NOT NULL DEFAULT false;
CREATE INDEX support_checks_by_kind ON support_checks(bot_id,kind,checked_at DESC);
CREATE INDEX support_visitors_expiry ON support_visitors(expires_at);
ALTER TABLE support_orders ADD COLUMN snapshot_at timestamptz;
ALTER TABLE documents ADD COLUMN web_source text;
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Keep return history and customer commitments. Roll back the binary.'; END $$;
-- +goose StatementEnd
