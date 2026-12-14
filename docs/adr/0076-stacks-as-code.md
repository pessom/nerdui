# 0076. Stacks as code

- **Status:** Accepted
- **Date:** 2026-12-14

## Context

#40 asks to describe the configuration in a Git repository, show the difference between Git
and the hosts, and apply it (Komodo's resource sync). Backups of stacks to Git (ADR-0075)
already write a repository layout: `<directory>/<environment>/stacks/<stack>/` with the compose
file and `stack.yaml`.

## Options considered

- **Scope:** every resource (users, roles, notifications, schedules…) as in Komodo, or stacks
  first (chosen): stacks are what changes most and what the layout already covers; other
  resources can follow with their own folders.
- **Applying:** automatically on every commit, like Git stacks in deploy mode, or **comparing
  and applying on request** (chosen): a mistake in the repository does not reach every host
  at once; automatic applying can come later with change windows (ADR-0074).
- **Secrets:** the repository has no secret values (ADR-0075): applying never writes secrets;
  it lists the secret variables a host still lacks.

## Decision

- A server setting (`gitops`): repository, branch, optional stored Git credential, directory,
  and how often to compare (off, 5 minutes … a day). `GET/PUT /api/v1/gitops` (settings
  permissions).
- `POST /api/v1/gitops/check` (`stacks:read`) clones the branch and compares each environment
  folder with its host (`GET .../stacks-export`): stacks to **create**, to **update** (compose
  file, non-secret variables), **extra** stacks the repository lacks, and **conflicts** that are
  not applied (a Git stack on one side only, a different Git source). It also lists offline
  environments, folders naming no environment, and environments the repository does not
  describe (left alone). The last result is kept in memory.
- `POST /api/v1/gitops/apply` (`stacks:deploy` and `stacks:write`) takes the commit that was
  reviewed; if the branch moved, it answers 409. As a job it creates managed stacks (compose
  file and variables) and Git stacks (URL, ref, compose path; public repositories, or a
  credential set later on the host), rewrites compose files, sets variables, and optionally
  deploys (where changed stacks run, new ones in the default namespace; stopped stacks stay
  stopped) and removes extra stacks. Requests go through the server's API (ADR-0070), so remote
  hosts are changed by their agents.
- With a compare interval, the server compares in the background and notifies (`git.update`)
  once per commit that has changes.
- The Server settings page gets a *Stacks as code* card with the settings, the differences and
  *Apply*.

## Consequences

- The repository written by a backup schedule can be edited and applied back; both may point
  to the same repository, but then a backup commits what the hosts have.
- Removing extra stacks deletes every stack of a described environment that the repository
  lacks: it is off by default.
