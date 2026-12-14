-- +goose Up
CREATE TABLE resource_limits (
    key text PRIMARY KEY,
    attempts integer NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX resource_limits_expiry ON resource_limits(expires_at);
CREATE TABLE generation_budgets (
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    day date NOT NULL,
    spent bigint NOT NULL CHECK (spent >= 0),
    PRIMARY KEY (tenant_id, day)
);
-- +goose Down
DROP TABLE generation_budgets;
DROP TABLE resource_limits;
