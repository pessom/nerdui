# 0062. Remote environments: nerdui agents

- **Status:** Accepted
- **Date:** 2026-12-02

## Context

One nerdui manages only the host it runs on. Users with several servers want them in one UI,
each with an online / offline status (#69), including servers behind NAT or a firewall that
accept no inbound connections (#70).

ADR-0006 prepared for this: the API already lives under `/api/v1/environments/{env}/...`, the
web UI routes are `/env/$env/...`, and `internal/environment` keeps a registry `env ID →
Runtime`. Its plan was an agent implementing `runtime.Runtime` remotely. Since then most
host features grew outside that interface and work with the local host directly:

- stack directories and files on disk (ADR-0008, ADR-0055), Git stacks (ADR-0039);
- image builds with a temporary context and `buildctl` (ADR-0061);
- volume browsing and backups through helper containers and local files (ADR-0050);
- host metrics from `/proc` (ADR-0054) and host warnings from `/proc` and `/sys` (ADR-0060);
- the web terminal, registry logins in the host's nerdctl config, the nerdctl compatibility
  check (ADR-0011, ADR-0017);
- background work per host: schedules (ADR-0048), automatic updates (ADR-0033), auto-heal,
  Git polling, volume backup schedules.

The database already keeps an environment ID on schedules, webhooks, variables, volume backups,
image updates, automatic updates, events and the audit log.

## Options considered

### What runs on the remote host

- **A thin agent serving `runtime.Runtime` over gRPC** (the ADR-0006 plan): a small agent, but
  every feature in the list above has to move behind new remote interfaces first, and each new
  feature needs its remote half. A large refactoring before the first remote host works.
- **nerdui itself in an agent mode**: the same binary, built for the host's nerdctl version
  (ADR-0017), serves the environment API of its own host. The server forwards
  `/api/v1/environments/{env}/...` to it. Every feature works remotely as it does locally.
  Server and agent must speak the same API version.
- **Remote containerd socket** (SSH tunnel to `containerd.sock`): nerdctl, compose, BuildKit
  and the host files must be on the same host as nerdui (ADR-0003), so this cannot work.

### Who connects to whom

- **Server → agent**: the agent listens on a port with TLS and a key. Simple, but every host
  needs an open inbound port; hosts behind NAT need a second transport later.
- **Agent → server**: the agent keeps an outbound connection to the server, and requests flow
  back through it. Works behind NAT and firewalls with no inbound rules; one transport for
  #69 and #70.
- **Both**: two transports to build, secure and test.

### Where background work of a remote host runs

- **On the server**, calling the agent: one place for settings, but a lost connection stops
  schedules, updates and auto-heal of that host.
- **On the agent**: a host keeps working on its own while the server is unreachable; the server
  shows and edits the work through the forwarded API.

## Decision

### Agent

- `nerdui agent` runs nerdui without the web UI, sign-in, users or roles. It manages its own
  host exactly like a server manages `local`: the same runtime, stack directories, jobs and
  background services, with its own SQLite database in its data directory.
- It serves only the environment API (`/api/v1/environments/local/...` and the per-environment
  parts of the global APIs below), and only through the tunnel; it opens no listening port.
- Install: the same release archive and systemd unit as the server, with `agent` arguments in
  `/etc/default/nerdui`; a container image works the same way.

### Tunnel

- The agent connects to `wss://<server>/api/v1/agents/connect` and keeps the connection,
  reconnecting with backoff. Streams are multiplexed over it (yamux), so HTTP requests and
  WebSockets (logs, stats, terminal, job output, events; ADR-0007) of many users share one
  connection.
- The server sends requests to the agent through the tunnel; the agent can call a small server
  API back through it (enrolment renewal, audit and notification forwarding).
- Only the server's port is needed. The server's certificate is pinned by the agent: the
  enrolment command contains its SHA-256 fingerprint, so self-signed certificates (ADR-0005)
  are safe. (Since ADR-0073 the agent checks the server's identity key on each TLS session
  instead, once it knows it, so the certificate can change.)

### Enrolment and identity

- An administrator adds an environment on a new **Environments** settings page (name, default
  namespace). nerdui shows a one-time enrolment command with a token valid for one hour, e.g.
  `nerdui agent join https://server:9443 --token … --fingerprint sha256:…`.
- On `join`, the agent creates an Ed25519 key pair, sends the public key with the token, and
  stores the server's URL and fingerprint. Later connections authenticate with the key
  (signed challenge); the token cannot be reused.
- Removing an environment on the server revokes its key and closes the tunnel. An agent can be
  enrolled again with a new token.
- New permission `environments:write` (ADR-0058): adding, editing and removing environments
  and creating enrolment tokens; only `admin` has it by default. Listing environments needs
  `system:read`, as before.

### Forwarding and authorization

- The server authorizes every request as today (sessions, API keys, roles; ADR-0009,
  ADR-0058), then forwards `/api/v1/environments/{env}/...` for a remote environment through
  the tunnel unchanged: the agent serves its host under the environment's ID, so jobs, events
  and stored items carry the server's ID for it. Request bodies, uploads, downloads and
  WebSockets stream through unchanged.
- Jobs of remote environments are found on the agents: the global job endpoints ask the online
  agents for a job the server does not run and forward the request, applying the job's
  visibility rule (ADR-0018) on the server.
- The forwarded request carries the acting user (ID, name) for the agent's job and event
  records. The agent trusts the tunnel and checks no permissions itself: only the server can
  reach it.
- The audit log stays on the server, which records forwarded changes like local ones.
  Changes made by the agent's background work are sent to the server's audit log and
  notifications through the tunnel, queued while it is offline.

### Environments in the server

- Environments are stored in the server's database (ID, name, kind `local` or `agent`,
  default namespace, agent public key, last seen, agent version). `local` stays as today and
  cannot be removed.
- Status: `online` while the tunnel is up; `offline` with the time it was last seen; and
  `incompatible` when the agent's nerdui major.minor differs from the server's. An incompatible
  agent stays connected but its environment API is refused with a clear error, so the user
  upgrades it.
- The environment selector in the header lists all environments with their status; an offline
  environment shows an error page with the last seen time instead of its lists.

### Global lists with per-environment items

Schedules, webhooks, variables, volume backup targets, automatic update logs and the event
history keep their global endpoints. For a remote environment, the items live on its agent:

- a list without an environment shows the server's items and those of every online agent, each
  with its environment; offline agents are reported as unavailable, as with `namespace=*`
  (#276);
- creating, changing or removing an item of a remote environment is forwarded to its agent.

Secrets the agent needs (Git credentials and registry logins used by its stacks, backup target
keys) are sent to it when an item that uses them is created there, and stay write-only as on
the server (ADR-0019, ADR-0039).

### Phases

1. Environments page, enrolment, `nerdui agent`, the tunnel, forwarding of the environment API,
   status in the selector (#69, #70).
2. Global lists across agents, audit and notification forwarding. Schedules, global
   variables, host alert thresholds and volume backup targets are done: requests name the
   environment with `?environment=` (or a schedule's `environment` field), the server forwards
   those of a remote environment after authorizing them, and the schedule list merges the
   server's and the online agents' items, naming unreachable agents in `unavailable`. Item IDs
   are unique per environment only, so clients address an item with its environment.
   Reports are done too: the agent's notifier hands events to an in-memory outbox (bounded,
   1000 events and job results), which posts them to the server over a stream the agent
   opens in the tunnel (`POST /report`, served by the hub on the server side of the yamux
   session). The server sets each event's environment to the agent's, sends the events to
   its channels and completes the audit entries of the jobs that forwarded requests started.
   Persisting the outbox across agent restarts is left for later.
3. Secrets for agents (Git, registries, backup targets), incoming webhooks of remote
   environments forwarded from the server's `/hooks/...`, the server without a local
   containerd. Webhooks are done: an agent's tokens (incoming webhooks and Git stack
   webhooks) start with its environment ID and a dot, which base64url tokens and environment
   IDs cannot contain. The server forwards a call whose prefix names a remote environment to
   its agent without checking the token, which only the agent knows by its hash; it answers
   404 for an unknown environment and 503 while the agent is offline. Webhook management
   follows the other per-environment items (`?environment=`, merged list).
   Secrets: instead of sending the server's secrets to agents, the secrets a remote host needs
   are entered for that host and kept by its agent, like its backup targets: Git credentials
   and known SSH hosts are per-environment items (`?environment=`). A secret then exists only
   where it is used, nothing is replicated or kept in sync, and a deploy key generated for a
   host is that host's own. Registry logins already were per environment (`nerdctl login` on
   the host). This replaces the "Secrets the agent needs ... are sent to it" paragraph above.
   A server without a local containerd is done: `--no-local-environment` registers no local
   environment and starts no host sampler. Settings of nerdui itself (notifications, sign-in,
   backups of its data) moved from an environment's Settings page to a **Server settings**
   page; an environment's page keeps the settings of its host. The start page is the local
   environment, otherwise the first remote one, otherwise the Environments page. With this,
   the three phases are implemented.

## Consequences

- Every feature works on remote hosts from the first phase, without moving host code behind
  new interfaces. The ADR-0006 note about a remote `runtime.Runtime` is superseded by this
  decision.
- Hosts need only outbound HTTPS to the server; nothing listens on them.
- Server and agents must be upgraded together (same major.minor); each agent uses the build
  for its own nerdctl version.
- A remote host keeps running its schedules, updates and auto-heal while the server is down.
- The server sees remote items only while their agents are online.
- The tunnel is a new attack surface on the server: enrolment tokens are short-lived and
  single-use, agents authenticate with keys, and an agent can only call the small callback API.
