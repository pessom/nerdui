# 0071. Scripts on the host

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

#105 asks to run shell scripts on a schedule on a host or on the hosts of a group, keeping
their output and status (Portainer's Edge Jobs). nerdui runs as root on the host (ADR-0003), so
a script is a root command, like the host shell (ADR-0065). Schedules (ADR-0048) already run
tasks on cron with a history, and the agent of a remote host runs that host's schedules on its
own (ADR-0062).

## Options considered

- **A schedule of a group on the server**, which sends the script to each member at every run:
  new members are included at once, but runs stop while the server is unreachable, and a root
  command crosses the tunnel at every run.
- **Schedules on each host** (chosen): a new schedule kind, kept and run by the host itself.
  Groups get actions that run a script on every member now, or create the schedule on every
  member.
- **Scripts as containers** (a script in a throwaway container with the host mounted): no new
  power, but it is root on the host all the same, only harder to read.

## Decision

- A schedule kind `host.script`: the target is the script (UTF-8, up to 64 KiB), `options.timeout`
  how long it may run (1 s to 24 h, default 1 h). It runs `/bin/sh -c` as nerdui's user (root)
  in its home with a minimal environment, in a process group killed on timeout or cancel. A
  non-zero exit code fails the run; the exit code is the job's `exitCode` result.
- The host decides, with the switch of its shell: only hosts started with
  `--enable-host-shell` accept and run such schedules (on an agent, its own switch). A
  schedule kept while the switch is turned off fails its runs.
- Creating, changing, running and deleting a `host.script` schedule needs `host:exec`
  besides `settings:write` (ADR-0058). For a remote host the server tells the agent whether
  the user has `host:exec` in a forwarding header it sets itself (a client's header is
  replaced); the agent checks it, since it checks no permissions otherwise.
- `POST /api/v1/environments/{env}/host/script` runs a script once as a job, with the same
  switch and permission.
- On a group (ADR-0069), with the group operations of ADR-0070:
  - `POST /api/v1/environment-groups/{id}/script` (`host:exec`) runs the script once on each
    member, at most 10 at a time by default, as that host's own job; the group job shows each
    host's status and the end of its output, and has a result per member.
  - `POST /api/v1/environment-groups/{id}/schedules` (`settings:write`, and `host:exec` for
    scripts) creates the same schedule, of any kind but `backup`, on each current member and
    answers with each member's schedule or error. Members joining later do not get it.
  The agent hands a job's output to the server on request (`?output=1`).
- Every schedule run now keeps the last 16 KiB of its job's output (migration 27), shown in the
  run history after the job is gone. Starting and changing scripts are in the audit log, the
  script's output is not.

## Consequences

- An administrator can schedule any root command on hosts that allow the shell; hosts that do
  not are unaffected.
- Schedules created on a group are independent afterwards: changing or deleting them is done
  per host.
