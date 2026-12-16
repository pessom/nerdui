-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only
--
-- External secret stores (#36, ADR-0079): connections to HashiCorp Vault / OpenBao and
-- Bitwarden Secrets Manager. A stack variable whose value is secret://<store>/<path>#<key>
-- gets its value from the store when the stack is deployed.

-- +goose Up

CREATE TABLE secret_stores (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL UNIQUE,
    -- vault or bitwarden
    kind         TEXT    NOT NULL CHECK (kind IN ('vault', 'bitwarden')),
    -- non-secret settings as JSON (address, mount, auth method, URLs...)
    settings     TEXT    NOT NULL DEFAULT '{}',
    -- the credentials as JSON, sealed with the secret key (token, secret ID, access token)
    credentials  TEXT    NOT NULL DEFAULT '',
    -- environments that may use the store, as a JSON array; empty: every environment
    environments TEXT    NOT NULL DEFAULT '[]',
    created_by   TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
) STRICT;

-- +goose Down

DROP TABLE secret_stores;
