-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- Configuration files for hosts (#106, ADR-0072): named sets of files the server keeps and
-- delivers to the hosts of a group, into <data-dir>/configs/<name>/ on each.

-- +goose Up

CREATE TABLE configs (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE,
    description TEXT    NOT NULL DEFAULT '',
    created_by  TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
) STRICT;

CREATE TABLE config_files (
    config_id INTEGER NOT NULL REFERENCES configs (id) ON DELETE CASCADE,
    -- relative path inside the config's directory, e.g. nginx/default.conf
    path      TEXT    NOT NULL,
    content   BLOB    NOT NULL,
    -- permission bits, e.g. 420 (0644)
    mode      INTEGER NOT NULL DEFAULT 420,
    PRIMARY KEY (config_id, path)
) STRICT;

-- +goose Down

DROP TABLE config_files;
DROP TABLE configs;
