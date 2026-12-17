# 0077. Deploy policies: allowed images

- **Status:** Accepted
- **Date:** 2026-12-16

## Context

#95 asks for a list of allowed registries and repositories: deploying an image from any other
source is blocked with a clear error (Portainer Business: registry access policies). Images
reach a host in many ways: a pull, creating or recreating a container (templates, image
updates), `compose up` and `compose pull` of a stack (by hand, from Git webhooks and automatic
deploys, group deploys, stacks as code). On remote environments (ADR-0062) the agent does this
work, some of it with no request from the server at all (automatic deploys and updates,
schedules).

## Options considered

- **Where to check:** in each API handler, or **in the runtime client** (chosen): every pull,
  container creation and compose up/pull of nerdui goes through it, so automatic work cannot
  slip past a check a handler forgot. The client gets a guard (`runtime.WithGuard`) that sees
  the images, the container spec and the loaded compose project; #81 checks the same
  deployments for privileged options.
- **Scope of a policy:** one list, per environment, per group of environments; or **a global
  list with an override per environment** (chosen by the user): production can allow only its
  registry while a development host allows everything, without rules from several groups to
  combine.
- **Remote environments:** the agent asks the server before each deployment, or **the server
  hands the agent its environment's policy** (chosen): automatic work keeps being checked while
  the server is unreachable. The agent stores it and checks with the last one it got.
- **Allow and deny lists:** an allowlist only; a deny list adds little for the question "which
  sources do we trust".

## Decision

- Patterns name a registry (`ghcr.io`), a namespace (`ghcr.io/acme`) or a repository
  (`docker.io/library/nginx`), each allowing the repositories below it, matched by whole path
  segments; a segment may use `*` and `?`. Docker Hub names may be short as in `nerdctl`
  (`nginx`, `acme/app`) and are stored in full. Tags and digests are not part of a pattern. An
  empty list allows every image.
- Settings of the server: `deploy-policy` (global) and `deploy-policy:env:<id>` (override).
  `GET/PUT /api/v1/deploy-policy`, `GET/PUT/DELETE /api/v1/deploy-policy/environments/{env}`
  with the settings permissions. Removing an environment removes its override.
- The server checks its local environments with their effective policy. It hands an agent the
  effective policy of its environment when the agent connects and whenever the policy changes
  (`POST /api/v1/agent/deploy-policy`, a server-only route of the agent).
- The guard runs before pulls, container creation and recreation, and `compose up`/`pull`; the
  compose project is loaded with the stack's variables, as `nerdctl compose` does. Services that
  are built (`build:`) are not checked: their image comes from the host. A denied deployment
  fails (403, or the job's error) naming the images and the allowed list.
- The Server settings page gets an *Allowed images* card: the global list and the environments
  with their own.

## Consequences

- Containers and stacks already running are left alone; a recreation or redeploy of an image
  the policy no longer allows fails until the image is allowed again.
- Not covered: base images pulled by image builds (BuildKit), images loaded from archives and
  then tagged, and anything run with `nerdctl` directly on the host. Those need `images:write`
  or host access, which a policy does not restrict.
- An agent that was offline while the policy changed checks with its previous policy until it
  connects again.
