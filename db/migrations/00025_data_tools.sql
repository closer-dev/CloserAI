-- +goose Up
-- No row grants access by default. A changed deployment invalidates old approvals.
CREATE TABLE support_data_tools (
    tenant_id uuid NOT NULL,
    bot_id uuid NOT NULL,
    code text NOT NULL,
    fingerprint text NOT NULL,
    approved_by uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    approved_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_id,code),
    FOREIGN KEY (tenant_id,bot_id) REFERENCES bots(tenant_id,id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE support_data_tools;
