-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- Rotation of agent keys (#101, ADR-0073): when an agent's key was last set. Existing agents
-- count from now, so upgrading does not rotate every key at once.

-- +goose Up

ALTER TABLE environments ADD COLUMN key_rotated_at INTEGER NOT NULL DEFAULT 0;
UPDATE environments SET key_rotated_at = unixepoch() WHERE length(public_key) > 0;

-- +goose Down

ALTER TABLE environments DROP COLUMN key_rotated_at;
