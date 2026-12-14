-- +goose Up
CREATE TABLE password_resets (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_hash text NOT NULL UNIQUE,
    auth_version bigint NOT NULL,
    issued_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz
);

CREATE TABLE password_reset_limits (
    key text PRIMARY KEY,
    attempts integer NOT NULL CHECK (attempts > 0),
    expires_at timestamptz NOT NULL
);
CREATE INDEX password_reset_limits_expiry ON password_reset_limits(expires_at);

-- +goose Down
DROP TABLE password_reset_limits;
DROP TABLE password_resets;
