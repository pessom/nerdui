-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only

-- name: ListConfigs :many
SELECT * FROM configs ORDER BY name;

-- name: GetConfig :one
SELECT * FROM configs WHERE id = ?;

-- name: CreateConfig :one
INSERT INTO configs (name, description, created_by, created_at, updated_at)
VALUES (@name, @description, @created_by, @now, @now)
RETURNING *;

-- name: UpdateConfig :one
UPDATE configs SET name = @name, description = @description, updated_at = @now WHERE id = @id
RETURNING *;

-- name: DeleteConfig :execrows
DELETE FROM configs WHERE id = ?;

-- name: ListConfigFiles :many
SELECT * FROM config_files WHERE config_id = ? ORDER BY path;

-- name: ListAllConfigFileSizes :many
SELECT config_id, path, length(content) AS size, mode FROM config_files ORDER BY config_id, path;

-- name: DeleteConfigFiles :exec
DELETE FROM config_files WHERE config_id = ?;

-- name: AddConfigFile :exec
INSERT INTO config_files (config_id, path, content, mode) VALUES (?, ?, ?, ?);
