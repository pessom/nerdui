-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only

-- name: ListEnvironments :many
SELECT * FROM environments ORDER BY name, id;

-- name: GetEnvironment :one
SELECT * FROM environments WHERE id = ?;

-- name: CreateEnvironment :one
INSERT INTO environments (id, name, default_namespace, enrol_token_hash, enrol_expires_at, created_by, created_at)
VALUES (@id, @name, @default_namespace, @enrol_token_hash, @enrol_expires_at, @created_by, @now)
RETURNING *;

-- name: UpdateEnvironment :one
UPDATE environments SET name = @name, default_namespace = @default_namespace WHERE id = @id
RETURNING *;

-- name: SetEnvironmentEnrolToken :execrows
UPDATE environments SET enrol_token_hash = @enrol_token_hash, enrol_expires_at = @enrol_expires_at
WHERE id = @id;

-- name: GetEnvironmentByEnrolToken :one
SELECT * FROM environments WHERE enrol_token_hash = ? AND enrol_token_hash <> '';

-- name: EnrolEnvironment :execrows
-- The token is used once: the key replaces any earlier agent's key.
UPDATE environments
SET public_key = @public_key, enrol_token_hash = '', enrol_expires_at = 0, agent_version = @agent_version,
    last_seen_at = @now, key_rotated_at = @now
WHERE id = @id AND enrol_token_hash = @enrol_token_hash AND enrol_expires_at > @now;

-- name: SetEnvironmentSeen :exec
UPDATE environments SET agent_version = @agent_version, last_seen_at = @now WHERE id = @id;

-- name: DeleteEnvironment :execrows
DELETE FROM environments WHERE id = ?;

-- name: SetEnvironmentKey :execrows
-- A rotated agent key (ADR-0073).
UPDATE environments SET public_key = @public_key, key_rotated_at = @now
WHERE id = @id AND length(public_key) > 0;
