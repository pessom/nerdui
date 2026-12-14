# 0075. Backing up the configuration of stacks to Git

- **Status:** Accepted
- **Date:** 2026-12-14

## Context

#41 asks to commit compose files and stack settings to a Git repository on a schedule, for
history and recovery. The encrypted backup of nerdui (ADR-0047) restores everything but is
opaque; a repository shows what changed and when. Stacks live on each host, remote ones on
their agents (ADR-0062). #40 (configuration as code) will read such a repository later.

## Options considered

- **What to write:** everything, including `.env` files and secret variables (a sensitive
  repository); secrets encrypted with a password (self-contained, but another password to
  keep); **no secret values** (chosen): compose files, the source of Git stacks, values of
  non-secret variables, names of secret variables and of `.env` keys. Secrets are restored
  from the encrypted backup of nerdui.
- **Who pushes:** each host its own folder (works while the server is down, but credentials on
  every host and push races); **the server collects** (chosen): one credential, one commit.

## Decision

- A schedule kind `stacks.git-backup` (server only, `settings:write` like other schedules)
  with a repository URL, a branch (default `main`, created when missing), an optional stored
  Git credential (ADR-0039) and a directory in the repository. Migration 31 adds the kind.
- Each host answers `GET /api/v1/environments/{env}/stacks-export` (`stacks:read`) with its
  stacks: mode, the compose file of managed and adopted stacks, the URL, ref and compose path
  of Git stacks, non-secret variable values, secret variable names and `.env` keys. Remote
  hosts answer through their agents.
- The server writes `<directory>/<environment>/stacks/<stack>/` with the compose file and
  `stack.yaml`, replacing the `stacks/` folder of every environment it reached and keeping
  the others (offline hosts, files written by people), and commits as `nerdui` only when
  something changed. A push that loses a race is retried once.
- The run history keeps the output: environments exported or skipped and the commit.

## Consequences

- The repository can be shared with the team without exposing secrets; restoring a host
  needs the encrypted backup for secret values.
- Compose files of Git stacks are not copied: they are in their own repository.
- #40 can apply the same layout in the other direction.
