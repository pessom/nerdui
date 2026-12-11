-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only

-- name: ListEnvironmentTags :many
SELECT environment_id, tag FROM environment_tags ORDER BY environment_id, tag;

-- name: DeleteEnvironmentTags :exec
DELETE FROM environment_tags WHERE environment_id = ?;

-- name: AddEnvironmentTag :exec
INSERT INTO environment_tags (environment_id, tag) VALUES (?, ?);

-- name: ListEnvironmentGroups :many
SELECT * FROM environment_groups ORDER BY name COLLATE NOCASE, id;

-- name: GetEnvironmentGroup :one
SELECT * FROM environment_groups WHERE id = ?;

-- name: CreateEnvironmentGroup :one
INSERT INTO environment_groups (name, description, kind, match_all, created_by, created_at, updated_at)
VALUES (@name, @description, @kind, @match_all, @created_by, @now, @now)
RETURNING *;

-- name: UpdateEnvironmentGroup :one
UPDATE environment_groups
SET name = @name, description = @description, kind = @kind, match_all = @match_all, updated_at = @now
WHERE id = @id
RETURNING *;

-- name: DeleteEnvironmentGroup :execrows
DELETE FROM environment_groups WHERE id = ?;

-- name: ListEnvironmentGroupMembers :many
SELECT group_id, environment_id FROM environment_group_members ORDER BY group_id, environment_id;

-- name: DeleteEnvironmentGroupMembers :exec
DELETE FROM environment_group_members WHERE group_id = ?;

-- name: AddEnvironmentGroupMember :exec
INSERT INTO environment_group_members (group_id, environment_id) VALUES (?, ?);

-- name: RemoveEnvironmentFromGroups :exec
DELETE FROM environment_group_members WHERE environment_id = ?;

-- name: ListEnvironmentGroupTags :many
SELECT group_id, tag FROM environment_group_tags ORDER BY group_id, tag;

-- name: DeleteEnvironmentGroupTags :exec
DELETE FROM environment_group_tags WHERE group_id = ?;

-- name: AddEnvironmentGroupTag :exec
INSERT INTO environment_group_tags (group_id, tag) VALUES (?, ?);
