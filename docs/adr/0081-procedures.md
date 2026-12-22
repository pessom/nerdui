# 0081. Procedures

- **Status:** Accepted
- **Date:** 2026-12-21

## Context

#83 asks for chains of steps, such as pull → build → deploy → notify, run in sequence or in
parallel, stopping on errors, and started by hand, on a schedule or from a webhook (Komodo:
procedures of stages, the actions of a stage run in parallel, batch actions by name patterns).
nerdui already runs each of these operations through its API, as jobs, on local and remote
environments (ADR-0062), and group deploys (ADR-0070) call the server's own API as a user
(`Handler.Local`).

## Options considered

- **Engine:** a new executor of runtime operations, or **steps that call the server's own API
  as a user** (chosen): every operation, its checks (deploy policies, ADR-0077 and ADR-0078),
  its job and its forwarding to agents are the API's; a step waits for the job it starts.
- **Whom an automatic run acts as:** a dedicated role per procedure, only manual runs, or **its
  owner, the user who saved it last, with the owner's permissions at the time of the run**
  (chosen by the user). A manual run acts as the caller.
- **Triggers:** cron and URL inside the procedure, or **the existing schedules and webhooks**
  (chosen by the user): a schedule kind `procedure.run` and a webhook target kind `procedure`.
- **Steps of the first version** (chosen by the user): stacks and containers, image pulls and
  builds, scripts on hosts, notifications; action scripts (#84) follow with #84.

## Decision

- A procedure (migration 33, table `procedures`) has a name, a description and stages; a stage
  has steps. Stages run one after another; the steps of a stage run at the same time. A failed
  step stops the procedure after its stage unless it may continue on error; stages and steps
  can be disabled.
- Steps: `stack` (up, down, start, stop, restart, pull, redeploy = up with pull, git-pull = pull
  the Git stack and redeploy), `container` (start, stop, restart, redeploy = pull and recreate),
  `image.pull`, `image.build` (from a Dockerfile or Git, as `POST /images/build`),
  `host.script` and `notify` (the new notification kind `procedure`). Every step but notify works
  on one environment or on each environment of a group; stack and container steps take a name or
  a pattern (`web-*`), matched against the environment's stacks or containers, at most 4 at once.
- Permissions `procedures:read`, `procedures:write` and `procedures:run` (operators get run).
  `Handler.Local` acts as an administrator, so the server checks before a run that the acting
  user has `procedures:run` and the permissions of every enabled step (for example
  `stacks:deploy`, `containers:write` for a redeploy, `host:exec` for a script); saving a
  procedure needs them too, as the saver becomes the owner. A run acting for an owner with
  `containers:privileged` carries it (ADR-0078).
- `GET/POST /api/v1/procedures`, `GET/PUT/DELETE /api/v1/procedures/{id}` and
  `POST /api/v1/procedures/{id}/run`; a run is the job `procedure.run`, one per procedure at a
  time, whose output shows each stage, step, environment and target. The procedure keeps its last
  run's status and job.
- Schedules of kind `procedure.run` and webhooks of target kind `procedure` (action `run`)
  belong to the server: no environment or namespace. Their runs act as the owner; a disabled or
  deleted owner, or one missing a permission, fails the run with the reason.
- A *Procedures* page lists, edits and runs procedures.

## Consequences

- Changing a user's role changes what their procedures may do on their next automatic run;
  someone else saving a procedure makes it theirs.
- The steps' own API calls are not audited one by one (as for group deploys): the manual run is,
  and the job records who or what started it.
- A procedure running on an agent's environment needs the agent reachable, as group deploys do.
