-- +goose Up
ALTER TABLE support_handoffs ADD COLUMN episode_id uuid REFERENCES support_episodes ON DELETE SET NULL;
ALTER TABLE model_attempts ADD COLUMN key_source text CHECK(key_source IN ('platform','local','fixture'));

-- +goose Down
ALTER TABLE support_handoffs DROP COLUMN episode_id;
ALTER TABLE model_attempts DROP COLUMN key_source;
