-- name: CreateUser :one
INSERT INTO users (tenant_id, email, password_hash, name, role)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: LockAuthTenant :one
SELECT id FROM tenants WHERE id = $1 FOR UPDATE;

-- name: CountActiveOwners :one
SELECT count(*) FROM users
WHERE tenant_id = $1 AND is_active AND role = 'owner';

-- name: UpdateUserAccess :one
UPDATE users SET role = $3, is_active = $4, auth_version = auth_version + 1
WHERE tenant_id = $1 AND id = $2
RETURNING *;

-- name: RevokeUserSessions :execrows
UPDATE users SET auth_version = auth_version + 1
WHERE tenant_id = $1 AND id = $2;

-- name: ChangeUserPassword :execrows
UPDATE users SET password_hash = $4, auth_version = auth_version + 1
WHERE tenant_id = $1 AND id = $2 AND auth_version = $3 AND is_active;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE email = $1;

-- name: GetUser :one
SELECT * FROM users
WHERE tenant_id = $1 AND id = $2;

-- name: ListUsers :many
SELECT * FROM users
WHERE tenant_id = $1
ORDER BY created_at;

-- name: MarkEmailVerified :one
UPDATE users SET email_verified_at = now()
WHERE id = $1
RETURNING *;
