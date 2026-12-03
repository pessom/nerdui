-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- Remote environments served by nerdui agents (#69, #70, ADR-0062). The local environment is
-- not stored: it always exists.

-- +goose Up

CREATE TABLE environments (
    -- short ID used in URLs, e.g. "web-1"
    id                TEXT    PRIMARY KEY,
    name              TEXT    NOT NULL,
    default_namespace TEXT    NOT NULL DEFAULT 'default',
    -- Ed25519 public key of the enrolled agent; empty until enrolment
    public_key        BLOB    NOT NULL DEFAULT x'',
    -- SHA-256 (hex) of the one-time enrolment token, and when it expires (Unix seconds);
    -- cleared on enrolment
    enrol_token_hash  TEXT    NOT NULL DEFAULT '',
    enrol_expires_at  INTEGER NOT NULL DEFAULT 0,
    -- nerdui version the agent reported, and when it was last connected
    agent_version     TEXT    NOT NULL DEFAULT '',
    last_seen_at      INTEGER NOT NULL DEFAULT 0,
    created_by        TEXT    NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL
) STRICT;

CREATE INDEX environments_enrol_token ON environments (enrol_token_hash) WHERE enrol_token_hash <> '';

-- +goose Down

DROP TABLE environments;
