# Remote environments

One nerdui server can manage several hosts. Every other host runs a **nerdui agent**: the same
`nerdui` binary started as `nerdui agent`. The agent connects to the server, and the server
shows the host as one more environment in the environment selector. See
[ADR-0062](adr/0062-remote-environments.md).

- The agent opens the connection, so the host needs no open port. It works behind NAT and
  firewalls; the host only has to reach the server's HTTPS port.
- Every feature works on the remote host: containers, stacks, images, builds, volumes and
  their files, networks, the terminal, host metrics.
- The server checks every request against the user's role first, then sends it to the agent.
  The audit log stays on the server.
- The agent keeps running the host's schedules, automatic updates and auto-heal on its own,
  also while the server is unreachable.

## Requirements

- The same nerdui **major.minor** version on the server and the agents, e.g. 0.4.x everywhere.
  An agent with another version stays connected, but its environment is unavailable until it is
  upgraded.
- On the host: containerd and nerdctl as for a server ([deployment.md](deployment.md)). Take the
  release archive built for the host's nerdctl version.
- From the host to the server: HTTPS (port 9443 by default). Through a reverse proxy, it must
  pass WebSockets ([reverse-proxy.md](reverse-proxy.md)).

## Adding a host

1. On the server, open **Environments** in the side menu and choose **Add environment**. You need
   the `environments:write` permission (administrators have it).
   - **ID**: used in URLs, e.g. `web-1`: lowercase letters, digits and dashes.
   - **Name**: shown in the environment selector.
2. nerdui shows an enrolment command. Its token works once and for one hour.
3. On the host, install the binary from the release archive and run the command as root:

   ```bash
   sudo install -m 0755 nerdui /usr/local/bin/nerdui
   sudo nerdui agent join https://nerdui.example:9443 --token <token> --fingerprint <fingerprint>
   ```

   `--fingerprint` pins the server's self-signed certificate (ADR-0005). It is left out when the
   server's certificate is signed by a CA (Let's Encrypt, your own certificate) or a reverse
   proxy terminates TLS.
4. Start the agent with the systemd unit from the archive:

   ```bash
   sudo install -m 0644 deploy/systemd/nerdui-agent.service /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl enable --now nerdui-agent
   ```

   Settings such as the containerd socket or the data directory go into `/etc/default/nerdui`,
   as for a server.

The environment shows as online in the selector within a few seconds. `journalctl -u
nerdui-agent` shows "connected to the server".

`join` stores the agent's key and the server's address in `/var/lib/nerdui/agent.json`, readable
only by root. Keep this file private: it lets the host act as this environment.

## Status

An environment can be:

- **online**: the agent is connected;
- **offline**: the agent is not connected; the server shows when it was last seen. Pages of the
  environment show an error until it is back;
- **incompatible**: the agent runs another nerdui major.minor; upgrade it.

## Upgrading

The server proves its identity to agents with a key bound to each TLS session
([ADR-0073](adr/0073-agent-identity.md)), so renewing or replacing its certificate does not
disconnect them. An agent enrolled with an older version learns that key the first time it
connects after both are upgraded: let every agent connect once before changing the server's
certificate. Agents' own keys are rotated every 90 days, or with the rotate button on the
**Environments** page while the agent is online.

Upgrade the server and the agents to the same version: install the new binary on each host and
restart `nerdui-agent`. While versions differ, the environments of older agents are unavailable.

## Removing a host

On the **Environments** page, remove the environment. The server revokes the agent's key and
closes the connection; the host's containers keep running. On the host, stop the agent:

```bash
sudo systemctl disable --now nerdui-agent
```

To connect the host again, create a new token (**New token**, or a new environment) and run
`nerdui agent join` again.

## Tags and groups

Tag environments on the **Environments** page (the tag button of a row), the local one too:
for example `prod`, `edge` or `region=eu`. On the **Groups** tab, group them:

- **By tags**: every environment with the group's tags is a member, also hosts tagged later.
  Choose whether an environment needs any of the tags or all of them.
- **Chosen environments**: a fixed list.

Each group shows its members now. Removing an environment removes it from its groups. See
[ADR-0069](adr/0069-environment-groups.md).

### Deploying a stack to a group

On the **Groups** tab, *Deploy a stack* (the rocket button) sends a compose file, and an
optional `.env` file, to every host of the group and deploys it as a stack of that name: it is
created where it does not exist and its files are replaced where it does. Options:

- **Pull images on every host before deploying**: no host changes its containers until every
  host has the images.
- **Hosts at once**: 1 rolls out one host after the other.
- **Retries per host**: failed steps are tried again 10 seconds later, e.g. while an agent
  reconnects. Invalid content is not retried.

The deploy runs as a job on the server; the jobs panel shows each host's progress and the
result per host. A failed host does not stop the others; deploy again to finish it. Hosts that
join the group later get the stack with the next deploy. Needs the *stacks:write* and
*stacks:deploy* permissions. See [ADR-0070](adr/0070-group-deploys.md).

### Scripts on a group

On the **Groups** tab, *Run a script* (the terminal button) runs a shell script as root on
every host of the group, either **now** (one job showing each host's output and exit status)
or **on a schedule on each host**: the schedule is created on every member, and each host runs
it on its own, also while the server is unreachable. Hosts need nerdui started with
`--enable-host-shell`; others report an error. Needs the *host:exec* and *settings:write*
permissions. See [ADR-0071](adr/0071-host-scripts.md).

### Configuration files

On the **Configs** tab, keep named sets of files (a proxy configuration, CA certificates…) and
*deliver* them to a group: every host gets them in `<data-dir>/configs/<name>/`, e.g.
`/var/lib/nerdui/configs/nginx/site.conf`, which its stacks mount:

```yaml
services:
  proxy:
    image: nginx
    volumes:
      - /var/lib/nerdui/configs/nginx/site.conf:/etc/nginx/conf.d/default.conf:ro
```

Delivering again rewrites the files in place, so running containers see the new content;
restart those that read it only at start. Needs *stacks:write*. See
[ADR-0072](adr/0072-host-configs.md).

## Settings and schedules of a remote host

A remote host keeps its own items in the agent's database, and the agent runs them, also while
the server is unreachable:

- **Schedules**: the Schedules page lists the server's schedules and those of every online
  agent, each with its environment. A new schedule goes to the environment chosen in it; it
  cannot be moved to another environment later. Agents that are offline are named above the
  list, their schedules are missing until they are back.
- **Webhooks**: on the host's **Settings** page, like the server's. The webhook URL points
  to the server, which forwards each call to the host's agent: tokens of a remote host start
  with its environment ID (`https://server/api/v1/hooks/web-1.…`). While the agent is
  offline, calls get `503`, so CI systems retry them. The same goes for the webhooks of Git
  stacks deployed on the host.
- **Git credentials and trusted SSH hosts**: on the host's **Settings** page. The host's
  agent clones the repositories of its Git stacks and image builds, so their tokens and deploy
  keys are stored there only; a deploy key generated for a host is that host's own.
- **Global variables, host alerts and volume backup targets**: on the host's **Settings**
  page. A backup target of a remote host is written by that host, so a local directory is on
  the host and S3 credentials are stored by its agent.

Through the API, requests about these items name the environment with `?environment=<id>`
(or, when creating a schedule, its `environment` field); without it they mean the server's own
items.

Notifications, sign-in and backups of nerdui's own data stay server-wide, on the **Server
settings** page.

## A server for agents only

A server can manage remote hosts only, without containerd on its own host: start it with
`--no-local-environment` (`NERDUI_NO_LOCAL_ENVIRONMENT=true` in `/etc/default/nerdui`). It
has no `local` environment and no host metrics of its own; nerdui opens the first remote
environment, or the Environments page while none is added. Everything else (users, roles,
notifications, the audit log, schedules of the agents) works as on any server. nerdctl and
containerd are then not needed on that host.

## Notifications and the audit log

The agent hands what its host reports to the server through the tunnel, and the server sends
it to its own notification channels: containers that died, ran out of memory or became
unhealthy, auto-heal, automatic updates, image and Git updates, failed jobs and host alerts.
Each event names the environment it comes from and the host's name.

Changes made through the server are recorded in the server's audit log like local ones; when
such a change runs as a job on the agent, the agent reports how it ended, so the entry shows
the result instead of staying *accepted*.

While the server is unreachable, the agent keeps up to 1000 events and job results and sends
them once it is back. They are kept in memory: those queued when the agent restarts are lost.

## Current limits

- The default namespace of a remote environment is taken by the agent when it joins.

## Troubleshooting

- **`enrolment refused: … unknown, used or expired`**: create a new token on the Environments
  page.
- **`the server's certificate fingerprint is …, expected …`**: the server's certificate changed
  (for example, its TLS directory was removed). Create a new token and join again with the new
  fingerprint.
- **The environment stays offline**: check `journalctl -u nerdui-agent`. The host must reach the
  server's URL, including its base path (for example `https://example.com/nerdui`).
