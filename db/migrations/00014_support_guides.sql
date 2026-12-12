-- +goose Up
CREATE TABLE support_incidents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    title text NOT NULL, details text NOT NULL, keywords text[] NOT NULL, next_update timestamptz NOT NULL,
    resolution text, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX support_active_incidents ON support_incidents(bot_id) WHERE resolution IS NULL;
CREATE TABLE support_subscribers (
    incident_id uuid NOT NULL REFERENCES support_incidents ON DELETE CASCADE,
    customer_id uuid NOT NULL REFERENCES customers ON DELETE CASCADE, PRIMARY KEY(incident_id,customer_id)
);
CREATE TABLE support_branches (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    code text NOT NULL, title text NOT NULL, address text NOT NULL, hours text NOT NULL, UNIQUE(bot_id,code)
);
CREATE TABLE support_branch_choice (
    conversation_id uuid PRIMARY KEY REFERENCES conversations ON DELETE CASCADE,
    branch_id uuid REFERENCES support_branches ON DELETE SET NULL, pending text NOT NULL DEFAULT ''
);
CREATE TABLE support_guides (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    code text NOT NULL,title text NOT NULL, keywords text[] NOT NULL, definition jsonb NOT NULL, UNIQUE(bot_id,code)
);
CREATE TABLE support_diagnoses (
    conversation_id uuid PRIMARY KEY REFERENCES conversations ON DELETE CASCADE, title text NOT NULL,
    definition jsonb NOT NULL, step text NOT NULL, model text NOT NULL DEFAULT '', history text[] NOT NULL DEFAULT '{}'
);
-- +goose Down
DROP TABLE support_diagnoses,support_guides,support_branch_choice,support_branches,support_subscribers,support_incidents;
