# 0080. Command-line client: nerduictl

- **Status:** Accepted
- **Date:** 2026-12-21

## Context

#88 asks for a command-line client for the main operations (list, deploy, logs) with API key
authentication (Komodo: `km`, Arcane: a Go CLI with device-code login). nerdui already has a
public API with API keys (ADR-0028, ADR-0053), jobs streamed over WebSockets (ADR-0007) and a
terminal over a WebSocket (ADR-0022). The server binary links nerdctl and containerd packages
and builds only for Linux, while people deploy from laptops with macOS or Windows and from CI.

## Options considered

- **Form:** subcommands of the server binary (`nerdui ctl …`), or **a separate binary**
  (chosen by the user): `nerduictl` uses only the HTTP API, links no runtime and builds for
  Linux, macOS and Windows on amd64 and arm64.
- **Sign-in:** an API key pasted by the user, a password sign-in from the terminal (two-factor
  authentication, passkeys and SSO make it hard), or **a browser sign-in like the OAuth 2.0
  device authorization grant (RFC 8628) plus API keys** (chosen): the user approves a code in
  nerdui, where they are signed in however their account requires, and chooses the key's
  access; CI passes a key in `NERDUI_TOKEN`.
- **API client:** generated from the OpenAPI document, or **hand-written for the commands**
  (chosen): a few endpoints, no generator in the build; `nerduictl api` reaches the rest.

## Decision

- `nerduictl` (`cmd/nerduictl`, `internal/cli`, cobra): `login`, `logout`, `context
  list|use|set-env`, `env ls`, `ps`, `container ls|start|stop|restart|kill|pause|unpause|rm|
  inspect|logs|exec`, `logs [-f]`, `exec`, `stack ls|up|down|start|stop|restart|pull|deploy`,
  `image ls|pull`, `job ls|watch|cancel`, `api <method> <path>` and `version`. Global flags:
  `--context`, `--server`, `-e/--env`, `-n/--namespace`, `-o table|json`, `--insecure`.
- Contexts (server, key, default environment and namespace, TLS options) are kept in
  `nerduictl/config.json` of the user's config directory, readable by the user only;
  `NERDUI_SERVER` and `NERDUI_TOKEN` override them.
- Containers are named as in `nerdctl`: name, ID or unique ID prefix, resolved from the list.
  Operations that run as jobs (stack operations, pulls) stream the job's output to standard
  error and fail with exit code 1 when the job fails; `--detach` prints the job's ID instead.
  `exec` exits with the command's exit code.
- Device sign-in on the server: `POST /api/v1/auth/device` (public) returns a device code and a
  user code `XXXX-XXXX` valid for 10 minutes; the page `/device?code=…` shows the client, its
  host and address and, after the user's approval with a password session, creates an API key
  `nerduictl on <host>` with the chosen access (`POST /api/v1/auth/device/{code}/approve`);
  `POST /api/v1/auth/device/token` hands it to the client once, answering
  `authorization_pending`, `slow_down`, `expired_token` or `access_denied` before. Pending
  sign-ins are kept in memory, at most 100, and 5 per client address. The approval is audited.
- Releases ship `nerduictl_<version>_<os>_<arch>` archives (zip for Windows).

## Consequences

- Keys created by sign-ins are ordinary API keys: listed and revoked under API keys, limited
  as chosen. `logout` forgets a context but does not revoke its key.
- A restart of the server drops pending device sign-ins; the client starts again.
- A phished user code would give the attacker a key; the approval page shows the client's host
  and address and asks to approve only a sign-in the user started.
- The job stream of a finished job now ends after its state (it waited for the client before).
