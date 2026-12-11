# 0072. Configuration files for hosts

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

#106 asks to deliver configuration files to hosts before the stacks that use them are
deployed (Portainer's Edge Configurations), e.g. a proxy configuration or certificates every
host of a group mounts. Groups (ADR-0069) and group operations (ADR-0070) exist.

## Options considered

- **Any path on the host** (`/etc/app/app.conf`, with owner and mode): flexible, but writing
  anywhere as root is the power of the host shell; scripts on the host (ADR-0071) already do
  that for hosts that allow it.
- **Extra files in a stack's directory**, sent with a group deploy: simple, but the files exist
  only with that stack.
- **A directory of nerdui on each host** (chosen): named sets of files kept by the server and
  written into `<data-dir>/configs/<name>/`, which stacks bind-mount. No root writes outside
  nerdui's own directory, so the stacks permissions suffice.

## Decision

- A **config** has a name (lowercase letters, digits, `. _ -`: its directory), a description
  and files: relative paths (no `..`, no absolute paths, up to 8 levels), content and
  permission bits (default 0644). At most 100 files, 1 MiB together. Configs live in the
  server's database (migration 28): `/api/v1/configs`, `stacks:read` to read, `stacks:write`
  to change.
- A host writes a config with `PUT /api/v1/environments/{env}/configs/{name}` (a remote host's
  agent does it in its own data directory). Files are rewritten **in place**, so containers
  that mount a file or the directory see the new content without being recreated; files no
  longer in the config are removed. Writes go through `os.Root`: a symlink in the directory
  cannot lead them elsewhere. `GET .../configs` lists what a host has, `DELETE` removes one.
- `POST /api/v1/configs/{id}/deliver` writes a config on every member of a group as a job
  (ADR-0070), at most 5 hosts at a time by default, with each member's directory or error as
  its result.
- The Environments page gets a *Configs* tab: configs with a text editor for their files
  (binary files are kept as they are) and *Deliver to a group*.

## Consequences

- Stacks mount `/var/lib/nerdui/configs/<name>/...` (with the default data directory); a
  program that reads its configuration only at start needs a restart after a delivery.
- Removing a config from the server keeps the files on the hosts; removing it from a host is
  explicit.
- The files are not encrypted on the server; secrets belong in encrypted stack variables
  (ADR-0049).
