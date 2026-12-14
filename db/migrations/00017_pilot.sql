-- +goose Up
ALTER TABLE support_policy_checks
 ADD COLUMN expectation jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN snapshot text,
 ADD COLUMN run_id uuid NOT NULL DEFAULT gen_random_uuid(),
 ADD COLUMN reviewed_by uuid REFERENCES users ON DELETE SET NULL,
 ADD COLUMN reviewed_at timestamptz;
ALTER TABLE support_gap_topics
 ADD COLUMN proposed text,
 ADD COLUMN dismissed text,
 ADD COLUMN fixed_at timestamptz,
 ADD COLUMN responsible uuid REFERENCES users ON DELETE SET NULL;
ALTER TABLE support_gaps ADD COLUMN excluded boolean NOT NULL DEFAULT false;
CREATE INDEX support_gaps_period ON support_gaps(bot_id,created_at DESC);
CREATE TABLE support_reviews (
 message_id bigint REFERENCES messages ON DELETE CASCADE,
 author uuid REFERENCES users ON DELETE CASCADE,
 category text NOT NULL, note text NOT NULL, suggestion text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(message_id,author)
);
CREATE TABLE support_controls (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
 topic_id uuid REFERENCES support_gap_topics ON DELETE SET NULL,
 message_id bigint REFERENCES messages ON DELETE SET NULL,
 question text NOT NULL, expected text NOT NULL, UNIQUE(bot_id,question)
);
CREATE TABLE support_rechecks (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), control_id uuid NOT NULL REFERENCES support_controls ON DELETE CASCADE,
 answer jsonb NOT NULL, passed boolean NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX support_rechecks_control ON support_rechecks(control_id,created_at DESC);
CREATE TABLE support_episodes (
 id uuid PRIMARY KEY, bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
 question_id bigint NOT NULL UNIQUE REFERENCES messages ON DELETE CASCADE,
 answer_id bigint REFERENCES messages ON DELETE SET NULL,
 topic text, reason text NOT NULL, series boolean NOT NULL, unresolved boolean NOT NULL,
 opened timestamptz NOT NULL, answered timestamptz, queued timestamptz, taken timestamptz, confirmed timestamptz
);
CREATE INDEX support_episodes_period ON support_episodes(bot_id,opened);
CREATE INDEX support_episodes_answers ON support_episodes(answer_id);
CREATE TABLE model_rates (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), provider text NOT NULL, model text NOT NULL,
 effective timestamptz NOT NULL, currency text NOT NULL CHECK(currency='RUB'),
 input_million numeric(18,6) NOT NULL CHECK(input_million>=0), output_million numeric(18,6) NOT NULL CHECK(output_million>=0),
 markup_bps integer NOT NULL CHECK(markup_bps>=0), UNIQUE(provider,model,effective)
);
CREATE TABLE model_attempts (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), tenant_id uuid REFERENCES tenants ON DELETE SET NULL,
 bot_id uuid REFERENCES bots ON DELETE SET NULL, purpose text NOT NULL, operation uuid NOT NULL,
 provider text NOT NULL, model text NOT NULL, request_id text,
 started timestamptz NOT NULL DEFAULT clock_timestamp(), elapsed_ms bigint,
 state text NOT NULL DEFAULT 'pending', input_tokens bigint, output_tokens bigint, total_tokens bigint,
 rate jsonb, cost numeric(36,16), estimate numeric(36,16), excluded text
);
CREATE INDEX model_attempts_period ON model_attempts(tenant_id,bot_id,started DESC);
CREATE UNIQUE INDEX model_attempts_once ON model_attempts(operation) WHERE estimate IS NOT NULL;

-- +goose Down
-- Keep the journal, decisions and revisions. Roll back the binary instead.
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Pilot history retained. Roll back the application without dropping records.'; END $$;
-- +goose StatementEnd
