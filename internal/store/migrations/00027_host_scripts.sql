-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- Scripts on the host (#105, ADR-0071): the host.script kind of schedules, and the end of each
-- run's output (the tables are rebuilt as in 00017).

-- +goose Up

CREATE TABLE schedules_new (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL UNIQUE,
    kind         TEXT    NOT NULL CHECK (kind IN ('prune', 'backup', 'stack.redeploy', 'stack.restart',
                                                  'container.redeploy', 'container.restart',
                                                  'image-updates.check', 'volume.backup',
                                                  'stack.start', 'stack.stop',
                                                  'container.start', 'container.stop',
                                                  'images.scan', 'host.script')),
    environment  TEXT    NOT NULL DEFAULT '',
    namespace    TEXT    NOT NULL DEFAULT '',
    -- the script of host.script
    target       TEXT    NOT NULL DEFAULT '',
    options      TEXT    NOT NULL DEFAULT '{}',
    secret       TEXT    NOT NULL DEFAULT '',
    cron         TEXT    NOT NULL,
    enabled      INTEGER NOT NULL DEFAULT 1,
    created_by   TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    last_run_at  INTEGER NOT NULL DEFAULT 0,
    last_status  TEXT    NOT NULL DEFAULT '',
    last_message TEXT    NOT NULL DEFAULT ''
) STRICT;
INSERT INTO schedules_new SELECT * FROM schedules;

CREATE TABLE schedule_runs_new (
    id          INTEGER PRIMARY KEY,
    schedule_id INTEGER NOT NULL REFERENCES schedules_new (id) ON DELETE CASCADE,
    trigger     TEXT    NOT NULL,
    started_at  INTEGER NOT NULL,
    finished_at INTEGER NOT NULL DEFAULT 0,
    status      TEXT    NOT NULL,
    message     TEXT    NOT NULL DEFAULT '',
    job_id      TEXT    NOT NULL DEFAULT '',
    -- the end of the job's output, kept after the job is gone
    output      TEXT    NOT NULL DEFAULT ''
) STRICT;
INSERT INTO schedule_runs_new (id, schedule_id, trigger, started_at, finished_at, status, message, job_id)
SELECT id, schedule_id, trigger, started_at, finished_at, status, message, job_id FROM schedule_runs;

DROP TABLE schedule_runs;
DROP TABLE schedules;
-- Renaming updates the reference of schedule_runs_new.
ALTER TABLE schedules_new RENAME TO schedules;
ALTER TABLE schedule_runs_new RENAME TO schedule_runs;
CREATE INDEX schedule_runs_by_schedule ON schedule_runs (schedule_id, started_at DESC);

-- +goose Down

DELETE FROM schedules WHERE kind = 'host.script';
ALTER TABLE schedule_runs DROP COLUMN output;
