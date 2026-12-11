# 0070. Deploying a stack to a group

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

#104 asks to deploy one stack to every host of a group (ADR-0069) in one action, with images
pulled first, retries on errors and several hosts at a time. Each host already creates, edits
and deploys stacks through the environment API, locally or through its agent (ADR-0062).

## Options considered

- **A stack of the group** kept on the server, with a version and a state per host, and a
  reconciler bringing new members and hosts that come back online to that version (Portainer's
  Edge Stacks). Powerful, but a second kind of stack with its own lifecycle, and a background
  process per group.
- **A one-time deploy** (chosen): an action that sends a compose file to the current members
  and deploys it, as a job with a result per host. Hosts keep ordinary stacks, editable as
  before. The stack of a group can come later on top of it.
- **Steps by the browser** (one request per host): no server work, but closing the page stops
  the rollout half way.

## Decision

- `POST /api/v1/environment-groups/{id}/deploy` with the stack name, the compose file, an
  optional `.env` file, the namespace (empty: each host's default), `prePull`, `parallel`
  (1–10 hosts at a time, default 1), `retries` (0–5, 10 s apart) and `removeOrphans`. It needs
  `stacks:deploy` and `stacks:write`, and starts a server job (`group.deploy`).
- For each member, the job uses the server's own API in process (`Handler.Local`: the same
  routes without authentication, called as the user who started the deploy), so remote hosts
  are reached through their agents exactly like a user's requests:
  1. the stack is created, or its compose file (and the `.env` file when given) replaced;
     unchanged files are not written;
  2. with `prePull`, `compose pull` runs on every member before any member deploys;
  3. `compose up` with pull (ADR-0042) deploys.
- Each host's own job runs on that host; the group job waits for it and logs each host's
  progress. Invalid content and missing permissions are not retried; other failures (offline
  agent, busy stack, failed pull or up) are retried. A failed host does not stop the others;
  its next steps are skipped. The job's result names each member `deployed` or
  `failed: <reason>`, and the job fails when a member failed.
- Members are resolved when the deploy starts; an empty group is refused (409).
- On the Groups tab, *Deploy a stack* opens a form and then the job in the jobs panel.

## Consequences

- A host that joins the group later does not get the stack until the next deploy.
- Writing files happens before deploying, so after a failed rollout some hosts may have the
  new files but run the old containers; deploying again finishes them.
- Server and agent API stay the same: the group deploy only uses existing endpoints.
