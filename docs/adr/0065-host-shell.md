# 0065. A shell on the host

- **Status:** Accepted
- **Date:** 2026-12-06

## Context

#67 asks for a terminal to the host itself from the browser, for administrators, with every
session audited. nerdui runs on the host as root (ADR-0003), so such a shell is root on the host:
anyone who can open it controls the machine, its containers and nerdui's own data. Containers
already have a terminal (ADR-0022) whose permission, `containers:exec`, the built-in `operator`
role has.

## Options considered

- **Reuse `containers:exec`**: operators would get root on the host.
- **On for administrators by default**: a stolen administrator session or API key would become
  root on every host without the owner having chosen it.
- **SSH through nerdui** (a jump host): needs keys and accounts on every host; the problem is
  the same with an extra credential.
- **An opt-in per host and a permission of its own** (chosen).

## Decision

- The host decides: `--enable-host-shell` (`NERDUI_ENABLE_HOST_SHELL`) on the server, and on
  each agent for its host. Off by default; `features.hostShell` of the environment status tells.
- A new permission `host:exec`, in the administration area (ADR-0058): `admin` has it, no
  other built-in role; custom roles and API keys get it only when chosen.
- `GET /api/v1/environments/{env}/host/shell` is a WebSocket with the container terminal's
  protocol (input and output in binary frames, resizes in text frames, the exit code at the
  end). nerdui starts `bash -l` (or `sh -l`) in a new session with a pseudo terminal
  (`containerd/console`), as its own user, in its home, with a minimal environment.
- Closing the WebSocket kills the session's process group. Opening a session is recorded in the
  audit log before it runs, like a container terminal; the log has who and where, not what was
  typed.
- A remote host's shell runs on its agent, through the tunnel (ADR-0062): the server checks
  `host:exec`, the agent checks its own switch.

## Consequences

- Turning it on is a deliberate, per-host choice; the UI shows the Host shell page with a red
  warning and explains how to turn it on where it is off.
- Keystrokes are not recorded: an administrator can do anything a root login can, and the audit
  log only proves that a session was opened.
- Programs started in the background with `setsid` or `nohup` leave the session and survive it,
  as with SSH.
