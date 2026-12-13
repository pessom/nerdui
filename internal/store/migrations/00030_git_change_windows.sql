-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- Change windows of Git stacks (#92, ADR-0074): automatic deploys only on the chosen weekdays
-- between two times (server time zone). window_days is a bit mask, bit 0 Sunday … bit 6
-- Saturday; 0 means no window (always allowed). Times are minutes after midnight.

-- +goose Up

ALTER TABLE git_stacks ADD COLUMN window_days INTEGER NOT NULL DEFAULT 0;
ALTER TABLE git_stacks ADD COLUMN window_start INTEGER NOT NULL DEFAULT 0;
ALTER TABLE git_stacks ADD COLUMN window_end INTEGER NOT NULL DEFAULT 0;

-- +goose Down

ALTER TABLE git_stacks DROP COLUMN window_end;
ALTER TABLE git_stacks DROP COLUMN window_start;
ALTER TABLE git_stacks DROP COLUMN window_days;
