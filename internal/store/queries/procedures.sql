-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only

-- name: ListProcedures :many
SELECT * FROM procedures ORDER BY name;

-- name: GetProcedure :one
SELECT * FROM procedures WHERE id = ?;

-- name: CreateProcedure :one
INSERT INTO procedures (name, description, stages, owner_id, owner, created_at, updated_at)
VALUES (@name, @description, @stages, @owner_id, @owner, @now, @now)
RETURNING *;

-- name: UpdateProcedure :one
UPDATE procedures
SET name = @name, description = @description, stages = @stages, owner_id = @owner_id, owner = @owner,
    updated_at = @now
WHERE id = @id
RETURNING *;

-- name: DeleteProcedure :execrows
DELETE FROM procedures WHERE id = ?;

-- name: SetProcedureLastRun :exec
-- An empty job keeps the recorded one: the run's end updates only its status.
UPDATE procedures
SET last_run_at = @last_run_at, last_status = @last_status,
    last_job = CASE WHEN @last_job = '' THEN last_job ELSE @last_job END
WHERE id = @id;
