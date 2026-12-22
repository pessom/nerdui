-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- Procedures (#83, ADR-0081): stored chains of stages and steps, run by hand, by the
-- procedure.run kind of schedules and by webhooks of the procedure kind (the schedules and
-- webhooks tables are rebuilt for their CHECK constraints, as in 00031).

-- +goose Up

CREATE TABLE procedures (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE,
    description TEXT    NOT NULL DEFAULT '',
    -- JSON array of stages
    stages      TEXT    NOT NULL,
    -- who saved it last: scheduled and webhook runs act as this user
    owner_id    INTEGER REFERENCES users (id) ON DELETE SET NULL,
    owner       TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    last_run_at INTEGER NOT NULL DEFAULT 0,
    last_status TEXT    NOT NULL DEFAULT '',
    last_job    TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE schedules_new (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL UNIQUE,
    kind         TEXT    NOT NULL CHECK (kind IN ('prune', 'backup', 'stack.redeploy', 'stack.restart',
                                                  'container.redeploy', 'container.restart',
                                                  'image-updates.check', 'volume.backup',
                                                  'stack.start', 'stack.stop',
                                                  'container.start', 'container.stop',
                                                  'images.scan', 'host.script',
                                                  'stacks.git-backup', 'procedure.run')),
    environment  TEXT    NOT NULL DEFAULT '',
    namespace    TEXT    NOT NULL DEFAULT '',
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
    output      TEXT    NOT NULL DEFAULT ''
) STRICT;
INSERT INTO schedule_runs_new SELECT * FROM schedule_runs;

DROP TABLE schedule_runs;
DROP TABLE schedules;
ALTER TABLE schedules_new RENAME TO schedules;
ALTER TABLE schedule_runs_new RENAME TO schedule_runs;
CREATE INDEX schedule_runs_by_schedule ON schedule_runs (schedule_id, started_at DESC);

CREATE TABLE webhooks_new (
    id             INTEGER PRIMARY KEY,
    name           TEXT    NOT NULL UNIQUE,
    environment    TEXT    NOT NULL,
    namespace      TEXT    NOT NULL,
    target_kind    TEXT    NOT NULL CHECK (target_kind IN ('stack', 'container', 'procedure')),
    -- stack name, container name or procedure ID
    target         TEXT    NOT NULL,
    action         TEXT    NOT NULL CHECK (action IN ('redeploy', 'restart', 'run')),
    token_hash     TEXT    NOT NULL UNIQUE,
    enabled        INTEGER NOT NULL DEFAULT 1,
    created_by     TEXT    NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    last_called_at INTEGER NOT NULL DEFAULT 0,
    last_job       TEXT    NOT NULL DEFAULT '',
    last_error     TEXT    NOT NULL DEFAULT ''
) STRICT;
INSERT INTO webhooks_new SELECT * FROM webhooks;
DROP TABLE webhooks;
ALTER TABLE webhooks_new RENAME TO webhooks;

-- +goose Down

DELETE FROM webhooks WHERE target_kind = 'procedure';
DELETE FROM schedules WHERE kind = 'procedure.run';
DROP TABLE procedures;
