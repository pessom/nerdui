-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- Vulnerability scans of images (#48, ADR-0067): the latest scans of each image with their
-- findings, and the images.scan kind of schedules (the tables are rebuilt as in 00017).

-- +goose Up

CREATE TABLE image_scans (
    id              INTEGER PRIMARY KEY,
    namespace       TEXT    NOT NULL,
    -- the reference scanned, and the image's content digest (its ID) at the time
    image           TEXT    NOT NULL,
    digest          TEXT    NOT NULL,
    scanned_at      INTEGER NOT NULL,
    -- ok or failed
    status          TEXT    NOT NULL CHECK (status IN ('ok', 'failed')),
    error           TEXT    NOT NULL DEFAULT '',
    scanner         TEXT    NOT NULL DEFAULT '',
    critical        INTEGER NOT NULL DEFAULT 0,
    high            INTEGER NOT NULL DEFAULT 0,
    medium          INTEGER NOT NULL DEFAULT 0,
    low             INTEGER NOT NULL DEFAULT 0,
    unknown         INTEGER NOT NULL DEFAULT 0,
    fixable         INTEGER NOT NULL DEFAULT 0,
    -- the findings as gzip-compressed JSON
    findings        BLOB    NOT NULL DEFAULT x'',
    user            TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX image_scans_by_image ON image_scans (namespace, image, scanned_at DESC);
CREATE INDEX image_scans_by_digest ON image_scans (namespace, digest, scanned_at DESC);

CREATE TABLE schedules_new (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL UNIQUE,
    kind         TEXT    NOT NULL CHECK (kind IN ('prune', 'backup', 'stack.redeploy', 'stack.restart',
                                                  'container.redeploy', 'container.restart',
                                                  'image-updates.check', 'volume.backup',
                                                  'stack.start', 'stack.stop',
                                                  'container.start', 'container.stop',
                                                  'images.scan')),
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
    job_id      TEXT    NOT NULL DEFAULT ''
) STRICT;
INSERT INTO schedule_runs_new SELECT * FROM schedule_runs;

DROP TABLE schedule_runs;
DROP TABLE schedules;
-- Renaming updates the reference of schedule_runs_new.
ALTER TABLE schedules_new RENAME TO schedules;
ALTER TABLE schedule_runs_new RENAME TO schedule_runs;
CREATE INDEX schedule_runs_by_schedule ON schedule_runs (schedule_id, started_at DESC);

-- +goose Down

DROP TABLE image_scans;
DELETE FROM schedules WHERE kind = 'images.scan';
