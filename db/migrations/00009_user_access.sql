-- +goose Up
ALTER TABLE users
    ADD COLUMN is_active boolean NOT NULL DEFAULT true,
    ADD COLUMN auth_version bigint NOT NULL DEFAULT 0 CHECK (auth_version >= 0);

-- +goose Down
-- Removing these fields also removes session revocations. Do not roll back
-- to an application that ignores auth_version without rotating the JWT key.
ALTER TABLE users DROP COLUMN auth_version, DROP COLUMN is_active;
