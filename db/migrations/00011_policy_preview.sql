-- +goose Up
ALTER TABLE documents ADD COLUMN revision_state text NOT NULL DEFAULT 'active'
    CHECK (revision_state IN ('active','draft','retired'));
CREATE TABLE support_policy_drafts (
    id uuid PRIMARY KEY REFERENCES documents ON DELETE CASCADE,
    base_id uuid NOT NULL REFERENCES documents ON DELETE CASCADE,
    bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE
);
CREATE TABLE support_policy_checks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    draft_id uuid NOT NULL REFERENCES support_policy_drafts ON DELETE CASCADE,
    question text NOT NULL, expected text NOT NULL DEFAULT '',
    before_answer jsonb, after_answer jsonb,
    UNIQUE(draft_id,question)
);
-- +goose Down
-- Keep originals and archived revisions out of legacy retrieval after downgrade.
UPDATE documents SET status='failed', published=false, index_retryable=false, error='Архив версии регламента' WHERE revision_state<>'active';
DROP TABLE support_policy_checks,support_policy_drafts;
ALTER TABLE documents DROP COLUMN revision_state;
