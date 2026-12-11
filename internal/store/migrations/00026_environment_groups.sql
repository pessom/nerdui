-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- Environment tags and groups (#103, ADR-0069). Tags and members name environments by ID
-- without a foreign key: the local environment is not stored.

-- +goose Up

CREATE TABLE environment_tags (
    environment_id TEXT NOT NULL,
    tag            TEXT NOT NULL,
    PRIMARY KEY (environment_id, tag)
) STRICT;

CREATE TABLE environment_groups (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    description TEXT    NOT NULL DEFAULT '',
    -- static: the chosen environments; dynamic: the environments with the group's tags
    kind        TEXT    NOT NULL CHECK (kind IN ('static', 'dynamic')),
    -- dynamic groups: 1 when an environment needs every tag, 0 when one is enough
    match_all   INTEGER NOT NULL DEFAULT 0,
    created_by  TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
) STRICT;

CREATE TABLE environment_group_members (
    group_id       INTEGER NOT NULL REFERENCES environment_groups (id) ON DELETE CASCADE,
    environment_id TEXT    NOT NULL,
    PRIMARY KEY (group_id, environment_id)
) STRICT;

CREATE TABLE environment_group_tags (
    group_id INTEGER NOT NULL REFERENCES environment_groups (id) ON DELETE CASCADE,
    tag      TEXT    NOT NULL,
    PRIMARY KEY (group_id, tag)
) STRICT;

-- +goose Down

DROP TABLE environment_group_tags;
DROP TABLE environment_group_members;
DROP TABLE environment_groups;
DROP TABLE environment_tags;
