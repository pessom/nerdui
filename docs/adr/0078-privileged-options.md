# 0078. Options that give power over the host

- **Status:** Accepted
- **Date:** 2026-12-16

## Context

#81 asks that dangerous options (`--privileged`, the host's network, mounting `/` and the like)
need a permission of their own: access to nerdctl is root, and a container with these options
is root on the host too. Today `containers:write` or `stacks:write` with `stacks:deploy` is
enough to create one. Automatic work (Git deploys and webhooks, schedules, image updates) runs
without a caller.

## Options considered

- **Permission:** a new `containers:privileged` (chosen), held by the admin and editor roles;
  custom roles and API keys get it explicitly. An environment can also refuse these options
  altogether, even with the permission (chosen together: a production host may never need
  them).
- **Automatic work:** by the permission of whoever configured it (a flag stored on each Git
  stack, webhook and schedule), or **approval by content** (chosen by the user): a deployment
  without the permission may only keep the dangerous options that already run. Approval is what
  runs: a recreated container may keep the options of the one it replaces, a stack service those
  of its running containers. Nothing new is stored, and a commit that adds `privileged: true`
  to a Git stack fails its automatic deploy until someone with the permission deploys it.
- **Where to check:** in the runtime guard of ADR-0077, which sees every container spec and the
  loaded compose project, automatic work included.

## Decision

- Dangerous options: privileged mode; the host's network, PID or IPC namespace; the
  capabilities ALL, SYS_ADMIN, SYS_MODULE, SYS_PTRACE, SYS_RAWIO, SYS_BOOT, SYS_TIME,
  DAC_READ_SEARCH, NET_ADMIN, BPF, PERFMON, MAC_ADMIN, MAC_OVERRIDE, SYSLOG; devices; bind
  mounts of `/`, system directories (`/etc`, `/proc`, `/run`, `/var/lib/containerd`…), their
  parents and nerdui's and nerdctl's data directories, except the stack's own directory;
  AppArmor or seccomp `unconfined`.
- The authorization guard marks the context of requests whose caller has
  `containers:privileged` (`Guard.Grants`); jobs keep the values of the request that started them
  (`jobs.Spec.Values`), so group deploys and stacks as code carry the caller's permission. The
  server tells an agent with `X-Nerdui-Agent-Privileged`, replacing what a client sent, like
  `host:exec` (ADR-0071). Webhooks and automatic work have no caller and no permission.
- The guard: no dangerous option, fine; the environment refuses them (`forbidPrivileged` in its
  deploy policy or the global one), refused; the caller has the permission, fine; otherwise only
  options already running pass. Refusals are 403 or the job's error, naming the options and the
  services.
- The Server settings card becomes *Deploy policy*, with *Refuse options that give power over
  the host* for every environment and per environment.

## Consequences

- After upgrading, an operator (or any role without the permission) can still redeploy and
  update stacks and containers that run with such options, but not add them or bring up a
  stopped stack that has them.
- Security options are not reported by `nerdctl inspect`: a running container is never taken
  to have AppArmor or seccomp `unconfined`, so automatic deploys of stacks with them always need
  someone with the permission.
- Custom roles and API keys made before do not have the permission.
