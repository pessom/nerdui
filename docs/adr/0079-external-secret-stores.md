# 0079. External secret stores

- **Status:** Accepted
- **Date:** 2026-12-16

## Context

#36 asks to fetch secret values from external stores at deploy time through a reference in a
variable (Dockhand supports 1Password, Vault, Infisical, Doppler, Bitwarden and others). Stack
variables (ADR-0049) are kept on each host, encrypted with its secret key; on remote
environments (ADR-0062) the agent deploys, often with nobody asking (Git auto-deploys,
webhooks, image updates).

## Options considered

- **Stores:** chosen by the user: HashiCorp Vault (and OpenBao, which speaks its API) and
  Bitwarden Secrets Manager. Others can follow behind the same reference.
- **Who reads the store:** each host with its own credentials, or **the server** (chosen by the
  user): credentials live in one place, and agents never get them. An agent asks the server
  through its tunnel when it deploys.
- **Bitwarden:** its SDK is Rust behind cgo; nerdui is built without cgo. The machine-account
  protocol is small: nerdui implements it as the SDK does (sign-in with the access token,
  HKDF-derived key opening the organization's key, AES-256-CBC with HMAC-SHA256 strings), checked
  against the SDK's test vector.

## Decision

- Stores are kept by the server (migration 32, table `secret_stores`): name, kind, settings
  (Vault address, KV mount and version, namespace, token or AppRole; Bitwarden identity and API
  URLs; an optional CA certificate) and credentials sealed with the server's secret key, never
  returned by the API. A store may be limited to some environments.
  `GET/POST /api/v1/secret-stores`, `PUT/DELETE /api/v1/secret-stores/{id}` and
  `POST /api/v1/secret-stores/{id}/check` (signs in and optionally reads one secret without
  returning it) with the settings permissions.
- A variable's value `secret://<store>/<path>#<key>` is a reference: Vault reads key `<key>` of
  the KV secret `<path>`; Bitwarden reads the secret whose ID is `<path>` (`#value`, the default,
  `#note` or `#key`). References are ordinary values: they show in the UI and go to Git backups
  (ADR-0075) and stacks as code (ADR-0076), as they hold no secret.
- References are resolved when `nerdctl compose` runs a stack (up, pull, start, restart), not
  when stacks are listed or checked. The server resolves its own hosts' directly; an agent sends
  the references through its tunnel (`POST /secrets/resolve`), and the server answers only for
  stores its environment may use. Values are not stored or logged.

## Consequences

- An agent cannot deploy a stack with references while the server is unreachable; the deploy
  fails with that reason.
- A store that is down or refuses fails the deploy and names the variable's store and path.
- Containers created without a stack do not use variables, so not references either.
