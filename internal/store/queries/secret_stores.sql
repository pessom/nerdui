-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only

-- name: ListSecretStores :many
SELECT * FROM secret_stores ORDER BY name;

-- name: GetSecretStore :one
SELECT * FROM secret_stores WHERE id = ?;

-- name: GetSecretStoreByName :one
SELECT * FROM secret_stores WHERE name = ?;

-- name: CreateSecretStore :one
INSERT INTO secret_stores (name, kind, settings, credentials, environments, created_by, created_at, updated_at)
VALUES (@name, @kind, @settings, @credentials, @environments, @created_by, @now, @now)
RETURNING *;

-- name: UpdateSecretStore :one
UPDATE secret_stores
SET name = @name, settings = @settings, credentials = @credentials, environments = @environments, updated_at = @now
WHERE id = @id
RETURNING *;

-- name: DeleteSecretStore :execrows
DELETE FROM secret_stores WHERE id = ?;
