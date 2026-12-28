# Changelog

All notable user-facing changes are documented here.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Detailed per-release notes are generated from Conventional Commits on GitHub Releases.

## [Unreleased]

## [0.8.0-rc.1] - 2026-12-28

First release candidate of 0.8: nerdui runs as a container that manages the host, now the first
installation method (#145, ADR-0084). The binary with systemd stays supported; no database
migrations.

### Upgrade notes

- To move from the binary to the container, follow "From the binary to the container" in
  `docs/deployment.md` (Container section): both use `/var/lib/nerdui`.
- If you started the earlier experimental container with `deploy/docker/compose.yaml`, check
  that `/opt/cni/bin` on the host is not an empty directory it created: on a nerdctl-full host
  it hides the CNI plugins from nerdctl.
- The container image of a release candidate is tagged `<version>-nerdctl2.3` or
  `<version>-nerdctl2.4` only; `latest` follows stable releases.

### Added

- nerdui runs as a container that manages the host, started with
  `deploy/docker/compose.yaml` — now the first installation method (#145, ADR-0084). In the
  container nerdui uses the host's nerdctl configuration, CNI plugins, BuildKit, systemd
  (healthcheck timers), iptables and AppArmor; the host shell and host scripts run on the host.
  At start it checks the mounts and stops with the list of missing ones. CI starts the image of
  every pull request with the compose file and checks it end to end.
- `--host-root` (`NERDUI_HOST_ROOT`, set by the image): where the host's root filesystem is
  visible, `/proc/1/root` with `--pid=host`.

### Changed

- `deploy/docker/compose.yaml` names the container `nerdui`, picks the image with `NERDUI_TAG`
  and no longer mounts `/opt/cni/bin`, `/run/netns` and `/etc/nerdctl`: on a nerdctl-full host
  the bind mount created an empty `/opt/cni/bin`, which hid the CNI plugins from nerdctl.

## [0.7.1] - 2026-12-26

Bug-fix release of 0.7.

### Fixed

- Files of Git and managed stacks were readable by root only under the systemd unit's
  `UMask=0077`, so containers running as another user (Grafana, for example) could not read the
  configuration files mounted from the stack (#387). Stack directories and files are now
  readable by others, except `.env` files and Git's data; the stacks and Git directories stay
  private to root. Existing stacks are fixed when nerdui starts.

## [0.7.0] - 2026-12-26

Fourth stable release: fleets of hosts, GitOps, security and automation. It contains everything
from the 0.4, 0.5, 0.6 and 0.7 pre-releases below (0.4.0, 0.5.0 and 0.6.0 were not released
separately), with no changes since 0.7.0-rc.1:

- fleets: environment tags and groups, deploys and scripts on a group, configs, agent key
  rotation (0.4);
- GitOps: scheduled backups of nerdui to S3 or a directory, change windows for Git stacks,
  backups of stacks to Git, stacks as code (0.5);
- security: allowed images, a permission for options that give power over the host, secrets
  from Vault / OpenBao and Bitwarden (0.6);
- automation: the `nerduictl` command-line client, procedures and JavaScript action scripts,
  sign-in with GitHub (0.7).

### Upgrade notes

- From 0.3.x: database migrations 26 to 33 are applied on start, with a backup
  (`nerdui.db.bak-v25-…`); an older nerdui does not start on the migrated database. The
  upgrade from 0.3.0 was checked on a test host.
- Upgrade the server and the agents together (same major.minor), and let every agent connect
  once before changing the server's certificate: agents learn the server's identity key then.
- Custom roles get none of the new permissions (`containers:privileged`, `procedures:*`): add
  them where wanted. Callers without `containers:privileged` can no longer deploy privileged
  options that are not already running.
- Download the build matching the host's nerdctl minor (`nerdctl2.3` or `nerdctl2.4`).

### Known limitations

- Rootless containerd is not supported.
- The container image is experimental (#145); install the binary with systemd.
- One single sign-on provider at a time.

## [0.7.0-rc.1] - 2026-12-26

First release candidate of 0.7, for automation; it includes everything of 0.6.0-rc.1, which is
not released as 0.6.0 separately. Highlights:

- `nerduictl`, a command-line client for Linux, macOS and Windows with browser sign-in;
- procedures: chains of deploys, restarts, pulls, builds, host scripts and notifications, run by
  hand, on schedules or from webhooks, and JavaScript action scripts as their steps;
- sign-in with GitHub (organization or team members).

Upgrading from 0.3.x: read the upgrade notes of 0.6.0-rc.1, 0.5.0-rc.1 and 0.4.0-rc.1 below too.

### Added

- Sign-in with GitHub and GitHub Enterprise Server (ADR-0083): a *GitHub* provider in Server
  settings → Single sign-on. Members of the chosen organization or team sign in and get an
  account named after their GitHub login; accounts are linked by the GitHub user ID.
- Action scripts (#84, ADR-0082): a *Script* step of procedures runs JavaScript with a client of
  the API (`nerdui.get/post/…`, `nerdui.wait`, `nerdui.run`, `log`), written in an editor with
  completions. Each call is checked against the permissions of the user the procedure runs for;
  users, settings, environments and the audit log are never available to scripts.
- Procedures (#83, ADR-0081): stored chains of stages whose steps run at the same time — stack
  and container operations by name or pattern, image pulls and builds, scripts on hosts and
  notifications — on one environment or every environment of a group. Run them from the new
  *Procedures* page, from a schedule (*Run a procedure*) or from a webhook; automatic runs act as
  the user who saved the procedure last. New permissions `procedures:read`, `procedures:write`
  and `procedures:run`, and the notification kind `procedure`.
- Command-line client `nerduictl` (#88, ADR-0080) for Linux, macOS and Windows: sign in through
  the browser (or with an API key), then list environments, containers, stacks, images and jobs,
  follow logs, open a terminal in a container, deploy a stack from a compose file and run stack
  operations and pulls with their output; `nerduictl api` calls any endpoint. See
  [docs/cli.md](docs/cli.md). Releases ship it for every platform.
- Device sign-in (#88): a page *Sign in a device* approves a client's code and gives it an API key
  with the chosen access.

### Upgrade notes

- Database migration 33 (procedures; rebuilds the schedules and webhooks tables) is applied on
  start, with a backup.
- Custom roles do not get the new procedures permissions: add them where wanted.

### Changed

- Dependencies updated: golang.org/x/crypto 0.62.0, golang.org/x/net 0.65.0, go-git 5.19.5 and
  others. No open security alerts; govulncheck and npm audit report nothing.

### Fixed

- The job stream of a job that had already finished did not end until the client closed it.

## [0.6.0-rc.1] - 2026-12-18

First release candidate of 0.6, for security; it includes everything of 0.5.0-rc.1, which is not
released as 0.5.0 separately. Highlights:

- allowed images: registries and repositories that deploys may pull from;
- options that give power over the host need their own permission and can be refused per
  environment;
- secrets from HashiCorp Vault / OpenBao and Bitwarden Secrets Manager in stack variables.

Upgrading from 0.3.x: read the upgrade notes of 0.5.0-rc.1 and 0.4.0-rc.1 below too.

### Added

- External secret stores (#36, ADR-0079): HashiCorp Vault / OpenBao and Bitwarden Secrets
  Manager, under Server settings. A stack variable whose value is
  `secret://<store>/<path>#<key>` gets the secret when the stack is deployed; the server reads
  it, for agents too, which never hold the store's credentials. Stores can be limited to some
  environments.
- Allowed images (#95, ADR-0077): under Server settings, a list of registries, namespaces and
  repositories that images may come from, for every environment, with an own list per
  environment. Pulls, new and recreated containers and stack deploys of other images are
  refused, automatic deploys and updates on agents included; running containers are left alone.
- Options that give power over the host (#81, ADR-0078): privileged mode, host network, PID or
  IPC, dangerous capabilities, devices, bind mounts of system paths and unconfined AppArmor or
  seccomp need the new `containers:privileged` permission (admin and editor roles). Automatic
  deploys and callers without it may only keep such options that already run. The *Deploy
  policy* card under Server settings can refuse them altogether, per environment too.

### Upgrade notes

- Database migration 32 (secret stores) is applied on start, with a backup.

## [0.5.0-rc.1] - 2026-12-16

First release candidate of 0.5, for GitOps; it includes everything of 0.4.0-rc.1, which is not
released as 0.4.0 separately. No more features are planned for 0.5.0. Highlights:

- scheduled backups of nerdui to S3-compatible storage or a host directory;
- change windows for automatic deploys of Git stacks;
- the configuration of stacks of every environment backed up to Git, without secret values;
- stacks as code: a repository describes the stacks, nerdui shows the differences and applies
  the reviewed commit.

Upgrading from 0.3.x: read the upgrade notes of 0.4.0-rc.1 below too.

### Added

- Scheduled backups of nerdui to a backup target (#109): a *Backup of nerdui* schedule can store
  its encrypted archives in a backup target (S3-compatible storage or a host directory, as for
  volume backups), in `nerdui-backups/`, keeping the newest ones. A target used by such a
  schedule cannot be deleted.
- Change windows of Git stacks (#92, ADR-0074): automatic deploys of a Git stack can be limited to
  weekdays and hours (*Deploy only in a change window*); commits found outside wait and are
  deployed when the window opens. Manual deploys are not limited.
- Backups of the configuration of stacks to Git (#41, ADR-0075): a *Back up stacks to Git*
  schedule commits the compose files and settings of the stacks of every reachable environment,
  without secret values, to a repository; nothing is committed when nothing changed.
- Stacks as code (#40, ADR-0076): under Server settings, a repository in the same layout describes
  the stacks of each environment; nerdui compares it with the hosts (on request or on an
  interval, with a notification) and applies the reviewed commit: creates and updates stacks and
  non-secret variables, optionally deploys them and removes stacks the repository lacks.

### Changed

- The nerdctl 2.4 build links nerdctl 2.4.4 (fixes `nerdctl logs --follow` with the `json-file`
  driver dropping entries); CI and the install check test nerdctl-full 2.4.4 (BuildKit 0.35.2
  with nine security fixes). nerdctl 2.4.x hosts keep working with any 2.4 patch release.

### Upgrade notes

- Database migrations 30 (change windows of Git stacks) and 31 (backups of stacks to Git) are
  applied on start, with a backup.

## [0.4.0-rc.1] - 2026-12-13

First release candidate of 0.4, for fleets of hosts: no more features are planned for 0.4.0.
Highlights:

- environment tags and groups, static or by tags;
- deploying a stack to every host of a group in one job;
- scripts on the host, on a schedule, once or on a group;
- configuration files delivered to the hosts of a group;
- agents check the server's identity per TLS session, so its certificate can change; agent
  keys are rotated.

### Added

- Environment tags and groups (#103, ADR-0069): tag environments, the local one too, on the
  Environments page, and group them on its new Groups tab, by tags (any or all of them) or by
  choosing environments. Each group lists its members now; hosts tagged later join at once.
  `PUT /api/v1/environments/<env>/tags`, `/api/v1/environment-groups`.
- Deploying a stack to a group (#104, ADR-0070): on the Groups tab, send a compose file (and
  optionally a `.env` file) to every host of a group and deploy it, as one job with a result per
  host. Images can be pulled on every host first; hosts are handled one or several at a time,
  and failed steps are retried. `POST /api/v1/environment-groups/<id>/deploy`.
- Scripts on the host (#105, ADR-0071): a *Script on the host* schedule runs a shell script as
  root with a timeout, and a script can be run once
  (`POST /api/v1/environments/<env>/host/script`). Only on hosts started with
  `--enable-host-shell`, and only for users with `host:exec`. On a group, *Run a script* runs it
  on every host now, as one job with each host's output, or creates the schedule on each host
  (`/api/v1/environment-groups/<id>/script`, `/api/v1/environment-groups/<id>/schedules`).
- Schedule runs keep the last 16 KiB of their output, shown in the run history (*Log*).
- Configuration files for hosts (#106, ADR-0072): the Configs tab of the Environments page keeps
  named sets of files and delivers them to a group: each host gets them in
  `<data-dir>/configs/<name>/` for its stacks to mount, rewritten in place on later deliveries.
  `/api/v1/configs`, `/api/v1/environments/<env>/configs`.

### Security

- Agents check the server's identity key on each TLS session instead of its certificate's
  fingerprint (#101, ADR-0073): renewing the self-signed certificate (every ~2 years) or
  switching to another certificate no longer disconnects every agent. Agents' signatures are
  bound to the session too.
- Agent keys are rotated every 90 days and on demand (*Rotate the agent's key* on the
  Environments page, `POST /api/v1/environments/<env>/agent-key`).
- Go 1.27.5 and golang.org/x/net 0.64.0: fixes in net/http and HTTP/2 (GO-2026-7039,
  GO-2026-7049, GO-2026-7051, GO-2026-7052).

### Changed

- Dependency updates: Mantine 9.9, golang.org/x/sys 0.51, modernc.org/sqlite 1.64,
  filippo.io/age 1.4, github.com/coder/websocket 1.8.16, golang.org/x/crypto 0.60, node
  26.14 in the container image.

### Upgrade notes

- Database migrations 26 (environment tags and groups), 27 (scripts on the host, output of
  schedule runs), 28 (configs) and 29 (agent key rotation) are applied on start, with a backup.
- Upgrade the server and the agents, and let every agent connect once before changing the
  server's certificate: agents learn the server's identity key on that connection.

## [0.3.0] - 2026-12-07

Third stable release: several hosts, roles and safer updates. It contains everything from the
0.3 pre-releases below, with no changes since 0.3.0-rc.1:

- remote environments: other hosts run `nerdui agent` and are managed from one server, with
  their schedules, webhooks, Git credentials, alerts and backups;
- roles: built-in (`admin`, `editor`, `operator`, `viewer`) and custom;
- safe automatic updates: scan before updating, roll back unhealthy containers;
- vulnerability scans of images with Trivy, on demand or on a schedule;
- building images with BuildKit; browsing registries: search, tags, pull, retag and delete;
- files inside containers, a root shell on the host (off by default), metrics for Prometheus,
  scheduled start and stop of containers and stacks;
- a stack dependency graph, a network topology view, `<All namespaces>` on the lists, about
  160 more built-in templates, including AI and LLM applications.

### Known limitations

- Rootless containerd is not supported.
- The container image is experimental (#145); install the binary with systemd.
- On Linux 7 with AppArmor (Ubuntu 26.04), images that signal their own processes hang or fail
  until the fixed `nerdctl-default` profile is in force: see "AppArmor on Linux 7" in
  docs/deployment.md.
- Single sign-on with Google or Microsoft Entra ID directly does not sign users in yet: their
  usernames contain `@`, which nerdui usernames cannot. Put dex or Authentik in front.
- Building images needs `buildctl` and a running `buildkitd` on the host.

### Upgrade notes

- From 0.2.0: database migrations 22 to 25 (roles, environments, schedule kinds, image scans)
  are applied on start, with a backup. Existing users keep the `admin` role; new users get
  `viewer` unless another role is chosen.
- Server and agents must run the same major.minor version.
- Settings of nerdui itself (notifications, sign-in security, single sign-on, backups of
  nerdui) are on the Server settings page.
- The built-in MariaDB template is replaced by Percona Server for MySQL; stacks deployed from
  it keep running unchanged.
- From a 0.3 pre-release: no migration since 0.3.0-rc.1.

## [0.3.0-rc.1] - 2026-12-07

First release candidate of 0.3: no more features are planned for 0.3.0. Highlights:

- safe automatic updates: scan before updating, roll back unhealthy containers;
- vulnerability scans of images with Trivy, on demand or on a schedule;
- a graph of how a stack's services, networks and volumes relate;
- browsing registries: search, tags, pull, retag and delete.

### Added

- Safe automatic updates (#55, ADR-0068): two more settings under *Automatic updates*. *Scan
  before updating* scans the current and the new image of a container and holds the update back
  when the new one has more critical (or critical and high) vulnerabilities. *Roll back
  unhealthy containers* keeps the previous container until the new one is healthy, or still
  running without a healthcheck, and restores it otherwise. Held-back updates are logged as
  *blocked* and not tried again until a newer image appears.
- Vulnerability scans of images (#48, ADR-0067): scan an image or all images of a namespace with
  Trivy, which nerdui runs in a temporary container (nothing to install on the host); on demand or
  with the new *Scan images* schedule. The image list shows critical and high counts; a dialog
  lists the findings with filters, the scan history and CSV/JSON exports. `--scanner-image`
  replaces the pinned Trivy image.
- Stack graph (#32): a Graph tab on the stack page shows what each service depends on (with the
  condition: started, healthy, completed), the networks it joins and the volumes it mounts,
  services in profiles included. A service opens its container, a network or volume its list.
  `GET /api/v1/environments/<env>/stacks/<name>/graph`.
- Browsing registries (#50, #94, ADR-0066): the Registries page searches Docker Hub or a
  registry's catalog, lists a repository's tags (with sizes and dates on Docker Hub), shows what
  a tag points to (digest, platforms, sizes, creation time), pulls it, copies it to a new tag
  and deletes it where the registry allows (every tag of the same image goes with it). Uses the
  host's logins; a remote host browses through its agent.

### Upgrade notes

- Database migration 25 (image scans, the images.scan schedule kind) is applied on start, with a
  backup. The first scan downloads Trivy (about 200 MB) and its database into the `nerdui`
  namespace.

## [0.3.0-alpha.6] - 2026-12-06

Sixth pre-release of 0.3. Highlights:

- files inside containers: browse, download and upload from the container page;
- a root shell on the host for administrators, off unless the host turns it on;
- metrics for Prometheus, also of remote hosts;
- scheduled start and stop of containers and stacks.

### Added

- A shell on the host (#67, ADR-0065): the Host shell page opens a root shell on the host of
  an environment. Off by default; turn it on per host with `--enable-host-shell`. Needs the new
  `host:exec` permission, which only administrators have; sessions are recorded in the audit
  log.
- Files inside containers (#21, ADR-0064): a Files tab on the container page browses a running
  container's files with its volumes, previews and downloads them (folders as `.tar.gz`) and
  uploads files into it. Paths resolve as inside the container and never reach the host. Needs
  the terminal's permission (`containers:exec`); `--disable-exec` turns it off too.
- Metrics for Prometheus (#68, ADR-0063): `/api/v1/environments/<env>/metrics` (host usage and
  the inventory of every namespace, also of remote hosts) and `/api/v1/metrics` (nerdui's
  version, jobs and environments), read with an API key. See
  [Metrics for Prometheus](docs/deployment.md#metrics-for-prometheus).
- Schedules start and stop containers and stacks (#23): new tasks *Start* and *Stop
  container*, *Start* and *Stop stack*, e.g. a test environment only during working hours.
  Stops by a schedule are not reported as crashes.

### Security

- Web build dependency updated: minimatch 11.0.10 (development only, not part of the release).

### Upgrade notes

- Database migration 24 (new schedule kinds) is applied on start, with a backup
  (`nerdui.db.bak-v23-…`); an older nerdui does not start on the migrated database.
- The host shell is off: it appears only on hosts started with `--enable-host-shell`, for
  users with the new `host:exec` permission (administrators).
- The Files tab of containers needs `containers:exec`, like the terminal, and is off with
  `--disable-exec`.

## [0.3.0-alpha.5] - 2026-12-06

Fifth pre-release of 0.3: remote environments are complete (ADR-0062). Highlights:

- schedules, variables, webhooks, Git credentials, host alerts and backup targets of remote
  hosts, managed from the server and kept by their agents;
- notifications and audit results from the agents' work;
- a server that manages agents only (`--no-local-environment`), and a Server settings page.

### Upgrade notes

- No database migration. Upgrade the server and the agents together (same major.minor).
- Notifications, sign-in security, single sign-on and backups of nerdui moved from an
  environment's Settings page to **Server settings** in the menu.

### Added

- Remote environments (ADR-0062, phase 2): the Schedules page lists the schedules of every
  online agent with the server's own, and creates, runs and edits them on the host they belong
  to. The Settings page of a remote host manages its global variables, host alerts and volume
  backup targets, kept by its agent. The API names the environment of these items with
  `?environment=`; the schedule list reports unreachable agents in `unavailable`.
- Agents report their host's events (died, unhealthy or out-of-memory containers, auto-heal,
  automatic updates, image and Git updates, failed jobs, host alerts) to the server, which
  sends them to its notification channels, and the results of jobs started through the server,
  which complete their audit log entries. Reports wait in the agent while the server is
  unreachable.
- Webhooks of remote hosts (ADR-0062, phase 3): managed on the host's Settings page; their URL
  points to the server, which forwards each call to the host's agent by the token's prefix (the
  environment ID). Git stack webhooks on remote hosts work the same way.
- Git credentials and trusted SSH hosts of remote hosts: managed on the host's Settings page
  and kept by its agent, which clones the repositories; Git stacks and image builds on the
  host use them. `?environment=` on `/git/credentials` and `/git/known-hosts`.
- `--no-local-environment` (`NERDUI_NO_LOCAL_ENVIRONMENT`): a server that manages remote hosts
  only and needs no containerd (ADR-0062).

### Changed

- Settings of nerdui itself (notifications, sign-in security, single sign-on, backups of
  nerdui's data) moved to a new **Server settings** page; an environment's Settings page keeps
  the settings of its host.

## [0.3.0-alpha.4] - 2026-12-05

Fourth pre-release of 0.3. Highlights:

- nerdctl 2.4.3 and containerd 2.4.3 packages, with the fixed AppArmor profile: images that
  switch user with `gosu` (MySQL, MariaDB, PostgreSQL) start again on Ubuntu 26.04;
- the AppArmor warning goes away once the fixed profile is in force.

### Changed

- The nerdctl 2.4 build links nerdctl 2.4.3 and containerd 2.4.3 (bug fixes: `nerdctl tag` with
  an image ID as the source, bind mount propagation, a hang after a failed file store lock).
  CI tests nerdctl 2.4.3 and containerd 2.3.8. nerdctl 2.4.x hosts keep working with any 2.4
  build.
- Both builds (nerdctl 2.3 and 2.4) generate the fixed `nerdctl-default` AppArmor profile of
  containerd 2.4.3, which no longer blocks images that switch user with `gosu` on Linux 7
  (ADR-0060).
- The AppArmor warning on Linux 7 is no longer shown once nerdctl is 2.4.3 or later and its
  fixed profile is loaded; it now tells how to replace the old profile after the upgrade
  (`sudo nerdctl apparmor unload nerdctl-default`). See
  [AppArmor on Linux 7](docs/deployment.md#apparmor-on-linux-7).

### Upgrade notes

- On Linux 7 hosts with AppArmor, replace the old `nerdctl-default` profile once after the
  upgrade (`sudo nerdctl apparmor unload nerdctl-default`, or reboot), then restart containers
  that hang. With nerdctl 2.3 on the host, nerdui loads the fixed profile only if it starts the
  first container after that; nerdctl 2.3 itself still has the old one.

## [0.3.0-alpha.3] - 2026-12-03

Third pre-release of 0.3. Highlights:

- remote environments: manage other hosts through `nerdui agent`, without opening a port on them;
- web build dependency updates closing 17 Dependabot alerts in a development-only package.

### Added

- Remote environments (#69, #70, ADR-0062): other hosts run `nerdui agent`, which connects to
  the server (no open port, works behind NAT) and serves the host's containers, stacks, images,
  volumes and networks through that connection. Add an environment on the new Environments
  page (or `POST /api/v1/environments`) to get a one-time `nerdui agent join` command; the
  server checks every request against the user's role before sending it to the agent. New
  permission `environments:write`; systemd unit `deploy/systemd/nerdui-agent.service`; guide
  [docs/remote-environments.md](docs/remote-environments.md).

### Security

- The web build's license check now uses tar 8 (17 Dependabot alerts, all fixed only in tar 8).
  tar is used only by that check and is not part of the release.
- Dependency updates: cbor 2.10.0, goose 3.30.2 and web development tools.

### Upgrade notes

- Database migration 23 (environments) is applied on start, with a backup
  (`nerdui.db.bak-v22-…`). An older nerdui refuses to start on the migrated database; to go
  back, restore that backup.
- Server and agents must run the same major.minor version.

## [0.3.0-alpha.2] - 2026-12-01

Second pre-release of 0.3. Highlights:

- `<All namespaces>` on the Images, Volumes, Networks, Stacks and Events lists;
- search on the Volumes page and links from containers to their stacks;
- a guide for image builds and a CloudBeaver template.

### Added

- `<All namespaces>` in the namespace selector of the Images, Volumes, Networks, Stacks and
  Events pages, as on Containers (#276). The lists get a Namespace column, and every row acts
  in its own namespace. Creating (pull, build, load, new volume, network or stack) needs one
  namespace. The Events page drops its own "All namespaces" switch. The list API accepts
  `namespace=*` for images, volumes, networks and stacks, and their items carry `namespace`.
- CloudBeaver template: web database manager from DBeaver.
- Image builds guide ([docs/image-builds.md](docs/image-builds.md)): setting up BuildKit, the
  build dialog, logs and troubleshooting. The Build dialog links to it.

### Changed

- Volumes page: a search field (name, labels, mountpoint, containers) and the All / Used /
  Unused filter in a toolbar under the header, as on Images, with the total size once sizes
  are calculated (#288).
- Containers: the compose project links to its stack page, in the group header, in a new
  Stack column when grouping is off, and on the container's Overview (#290).

### Security

- Web build dependencies updated: cross-spawn 7.1.2 and glob 14.0.7. They are used only to
  build the web UI and are not part of the release.

## [0.3.0-alpha.1] - 2026-11-28

First pre-release of 0.3, still for one host. Highlights:

- roles: built-in and custom, with pages showing only what a role allows;
- building images with BuildKit from a Dockerfile, a Git repository or an archive;
- templates for single containers and about 160 more built-in templates, including AI and LLM
  applications and a sandbox category;
- containers of all namespaces in one list, a network topology view, a usage filter for
  volumes, single sign-on provider presets;
- a warning when AppArmor on Linux 7 blocks containers.

### Added

- Volumes: a usage filter (All / Used / Unused) like on the Images page.
- Single sign-on: a *Provider* list with settings for Google, Microsoft Entra ID, GitLab,
  Keycloak, Authentik, Authelia, Okta, Auth0, Zitadel and dex fills the empty issuer URL, scopes
  and button label, shows where to create the client and links to the provider's documentation;
  typed values and the client secret are kept. GitHub needs an OpenID Connect bridge such as dex
  (#99).
- Networks: a _Topology_ view next to the table draws networks and the containers attached
  to them, with each container's address on every network; a container on several networks
  is linked to each, and a click opens its page (#61).
- Roles: `admin`, `editor`, `operator` (start, stop, restart, terminal, deploy) and `viewer`
  built in, and custom roles from the same permissions as API keys, e.g. an editor without the
  terminal. Give users a role on the Users page; the menu shows only the sections a role may open.
  Nobody can give a role or manage a user with permissions they do not have, and the last
  active administrator keeps the admin role (#78, #102, ADR-0058). Pages show only the
  actions a role allows: a viewer sees no buttons that change anything, an operator can start
  and stop but not remove, the terminal tab needs `containers:exec`, and settings are shown
  read-only without `settings:write`.
- Single sign-on: a role for accounts created at the first sign-in (_Role of new accounts_).
- Templates for containers: a template with one service deploys as a stack or as a container,
  through the new container form filled in from the template; **Save as template** on a
  container's page turns its settings into a template (a one-service compose file, secrets
  left out as variables), to start it again here or on another host (#19, ADR-0059,
  docs/templates.md).
- Stack templates: Percona Server for MySQL replaces MariaDB in the built-in catalog, also as
  the database of the WordPress template. Stacks deployed from the old templates keep running
  unchanged. _Mine_ explains how to add templates of your own when it is empty.
- About 120 more built-in templates: MySQL, MongoDB (also with Mongo Express), CouchDB,
  Cassandra, Neo4j, ArangoDB, ClickHouse, Elasticsearch (also with Kibana), Logstash, Fluentd,
  InfluxDB with Telegraf, Chronograf, Kapacitor, RabbitMQ, NATS, ZooKeeper, Mosquitto,
  Memcached, Spark, Storm, Flink, Apache httpd, Caddy, Traefik, HAProxy, Varnish, Hitch, Kong,
  KrakenD, Tomcat, Jetty, TomEE, Liberty, Jenkins, SonarQube, the registry, Vault, Consul,
  Nextcloud, ownCloud, Ghost, Drupal, Joomla, Backdrop, MediaWiki, XWiki, Matomo, Odoo,
  EspoCRM, Redmine, Friendica, Rocket.Chat, TeamSpeak, ZNC, Eggdrop and others; images no longer
  maintained are replaced by their successors (Eclipse Temurin for OpenJDK, `jenkins/jenkins`,
  `hashicorp/vault`). A new _sandbox_ category keeps base and language images (Alpine, Ubuntu,
  Python, Node.js, Go, Rust, Haskell, R, Java, …) running to work in them from the terminal.
- Templates for AI and LLM applications in a new *ai* category: Ollama, Open WebUI (with
  Ollama), LocalAI, LobeChat, AnythingLLM, Flowise, Langflow, n8n, LiteLLM (with PostgreSQL),
  Arize Phoenix, the vector databases Qdrant, Chroma, Weaviate and pgvector, the search engines
  SearXNG, Meilisearch and Typesense, speech to text with Whisper ASR and Wyoming Whisper, text
  to speech with OpenAI Edge TTS and embeddings with Infinity. They run on the CPU; a GPU has
  to be passed to the container.
- A warning on the host's pages when AppArmor on Linux 7 (Ubuntu 26.04) blocks signals inside
  containers: images that switch user with `gosu` (MySQL, MariaDB, Percona, PostgreSQL and
  others) hang at start there. docs/deployment.md explains the check and the ways out
  (ADR-0060).
- Build images (#45): **Build** on the Images page builds with BuildKit from a Dockerfile
  written in the dialog, a Git repository (with the Git credentials of Git stacks, optionally
  from a subdirectory) or an uploaded tar or tar.gz context, with tags, build arguments,
  target, no cache and pull, and optionally pushes the tags. The build runs as a job with its
  log and can be cancelled. Needs `buildkitd` on the host; the dialog says when it is not
  running (ADR-0061).
- Containers of all namespaces: `<All namespaces>` in the namespace selector of the
  Containers page lists every namespace at once, with a Namespace column, compose projects
  kept apart per namespace and search by namespace; actions apply in each container's own
  namespace (#276).

### Changed

- New users get the `viewer` role unless another one is chosen; existing users stay
  administrators. Single sign-on settings saved from now on give new accounts `viewer` by
  default.

### Fixed

- Recreating a container could leave the previous one running next to the new one when
  something (a containerd restart applying the restart policy) started it again meanwhile; it
  is now stopped again and removed.

### Known limitations

- One host per nerdui instance; multiple environments and remote agents are planned (#69, #70).
- Rootless containerd is not supported.
- The container image is experimental (#145); install the binary with systemd.
- On Linux 7 with AppArmor (Ubuntu 26.04), images that signal their own processes (`gosu`
  entrypoints such as MySQL or MongoDB, Elasticsearch, the first start of InfluxDB) hang or
  fail until the host setting is changed: see "AppArmor on Linux 7" in docs/deployment.md.
- Single sign-on with Google or Microsoft Entra ID directly does not sign users in yet: their
  usernames contain `@`, which nerdui usernames cannot. Put dex or Authentik in front.
- Building images needs `buildctl` and a running `buildkitd` on the host.

### Upgrade notes

- Database migration 22 (roles) is applied on start, with a backup. Existing users keep the
  `admin` role.
- The built-in MariaDB template is replaced by Percona Server for MySQL; stacks deployed from
  it keep running unchanged.

## [0.2.0] - 2026-11-26

Second stable release: operations and automation for one host. It contains everything from the
0.2 pre-releases below and the changes listed here:

- automatic image updates, schedules, Git stacks with webhooks and polling, incoming webhooks;
- container health with auto-heal, host metrics with alerts and notifications;
- encrypted stack variables, stack templates, a file editor for stacks, stack deletion;
- volume backups (host directory or S3), backups of nerdui itself, image archives, a volume
  browser;
- audit log, two-factor authentication, passkeys, single sign-on with OpenID Connect, API keys
  limited to chosen permissions, Let's Encrypt certificates, sub-path deployment.

### Added

- Single sign-on with an OpenID Connect provider (Keycloak, Authentik, dex, Google…): a button
  on the sign-in page, set up under Settings. Accounts are linked by username; with a group
  set, only its members can sign in and get an account at the first sign-in. The provider
  checks the second factor; passwords keep working (#76, ADR-0056, docs/sso.md).
- Passkeys (WebAuthn): add them on the Account security page; a passkey is a second factor and
  signs in without a password ("Sign in with a passkey"). Needs nerdui on a host name with a
  trusted certificate, or on localhost (#226, ADR-0057).

### Fixed

- "I saved them" did nothing on the required two-factor setup page: the app sent the user back
  to it with the cached session.
- A schedule started right after its previous run finished could be refused as still running.

### Known limitations

- One host per nerdui instance; multiple environments and remote agents are planned (#69, #70).
- Every user is an administrator; roles are planned (#78). API keys can be limited.
- Rootless containerd is not supported.
- The container image is experimental (#145); install the binary with systemd.
- Passkeys and single sign-on are covered by automated tests; report problems with your
  browser or identity provider as issues.

### Upgrade notes

- From 0.2.0-alpha.2: database migrations 20 (single sign-on links of users, sign-in method of
  sessions) and 21 (passkeys) are applied on start.
- From 0.1.x: read the upgrade notes of 0.2.0-alpha.1 and 0.2.0-alpha.2 too; migrations run
  automatically at start, with a backup.

## [0.2.0-alpha.2] - 2026-11-25

Second preview of 0.2: container health and auto-heal, schedules, encrypted stack variables,
volume and nerdui backups, stack templates, a file editor for stacks, stack deletion, host
metrics with alerts, API keys limited to chosen permissions, image archives, a volume browser
and sub-path deployment.

### Added

- Container health: the container page shows the healthcheck, its status, failing streak and
  last results; a `container.unhealthy` notification reports containers that turn unhealthy,
  and containers labeled `nerdui.auto-heal=true` are restarted, at most 3 times an hour, with a
  `container.autoheal` notification (#22, ADR-0043).
- Healthcheck in the container form: the image's, a custom command with interval, timeout,
  start period and retries, or none, and a "Restart when unhealthy" switch (#237).
- Image archives for hosts without registry access: Save as tar downloads one or more images
  for the host's platform, Load on the images page uploads an archive from `nerdctl save` or
  `docker save` (also gzip-compressed); like `nerdctl save` and `nerdctl load` (#46,
  ADR-0044). Behind nginx, raise `client_max_body_size` (docs/reverse-proxy.md).
- Volume browser: Browse on the volumes page lists a volume's files, previews text files and
  downloads a file, a folder or the whole volume as `.tar.gz`; read-only, confined to the volume
  (#58, ADR-0045).
- Sub-path deployment: `--base-path /nerdui` serves nerdui under `https://example.com/nerdui/`
  behind a reverse proxy that passes or strips the prefix; examples for Caddy, nginx and
  Traefik in docs/reverse-proxy.md (#222, ADR-0046).
- Backups of nerdui's own data: Settings → Backup downloads a password-encrypted archive of
  the database (users, settings, credentials) and the managed and Git stacks;
  `nerdui admin restore` restores it on a stopped nerdui, also on a new server with other
  directories (#89, ADR-0047).
- Schedules: cron schedules for prune, backups of nerdui (kept in a host directory, newest N),
  restarts and redeploys of stacks and containers, and image update checks, with a history of
  runs, manual runs and descriptions in words; Git polling is listed there too (#82, ADR-0048).
- Stack variables: global variables (Settings) and each stack's own (its Variables tab), with
  secrets that are never shown again. They are encrypted in the database with a key file
  (`<data-dir>/secret.key`, `--secret-key-file`) and passed to `nerdctl compose` as
  environment variables, so compose files use them as `${NAME}`; they win over `.env`
  (#35, ADR-0049).
- Volume backups: tar.gz archives of volumes in a host directory or an S3 bucket (AWS, MinIO,
  Backblaze B2…), backed up now from the volume's Backups dialog or by a "Backup of a volume"
  schedule that keeps the newest N, optionally stopping the containers that use the volume;
  restore replaces a volume's contents or creates a new volume (#59, ADR-0050).
- Stack templates: a catalog of applications (PostgreSQL, MariaDB, Redis, WordPress, Gitea,
  Vaultwarden, Grafana and more), registries by URL in Arcane's registry.json format, and
  templates saved from your own stacks; deploying one fills its variables in a form, stores
  secrets as encrypted variables of the new stack and starts it (#33, #34, ADR-0051).
- Deleting stacks: Delete on a stack created in nerdui (in the stacks directory or from Git)
  takes it down, optionally with its volumes, and removes its files, Git settings and
  variables; the stack name confirms (#248, ADR-0052).
- API keys limited to chosen permissions, besides read-only and full access; a key cannot
  create keys, and the audit log names the key that acted (#80, ADR-0053).
- Host metrics: the overview shows CPU, memory, swap, load, network and disk usage of the host
  with charts of the last 1, 6 or 24 hours; thresholds for CPU, memory and disks send a
  `host.alert` notification, and another when the value is back below (#64, ADR-0054).
- Files tab on the stack page: the tree of the stack's directory with an editor, to create,
  edit and delete override files, configs and other files; paths cannot leave the directory,
  the compose file cannot be deleted, and Git stacks are read-only (#27, ADR-0055).

### Changed

- Image update checks run from a schedule under Schedules: the interval set in Settings → Image
  updates becomes that schedule at the first start. The API endpoints
  `GET/PUT /environments/{env}/settings/image-updates` are removed.
- Down on the stack page has a stop icon: it removes containers, not files. Git stacks are
  deleted with Delete; the Remove button of the Git panel is gone (the API endpoint stays).

### Fixed

- Restarting a container from nerdui (also from webhooks and stack operations) no longer sends
  a "container exited" notification.
- Editing a container, automatic updates and webhooks that recreate it keep a healthcheck set
  with `--health-cmd`; before, the new container had none (#237).
- Saving a stack template checks that its compose file is valid YAML.

### Upgrade notes

- Database migrations 15 (schedules), 16 (stack variables), 17 (volume backups), 18 (stack
  templates) and 19 (API key permissions, key names in the audit log) are applied on start.
- Variables and secrets are encrypted with `<data-dir>/secret.key`, created on first start:
  keep it with the database; nerdui's own backups include it (docs/deployment.md).

## [0.2.0-alpha.1] - 2026-11-22

First preview of 0.2: automatic updates with notifications, Git stacks with push webhooks and
polling, incoming webhooks, audit log, two-factor authentication, Let's Encrypt certificates,
operations on one stack service, container processes and image history.

### Added

- Automatic updates: containers and compose services labeled `nerdui.auto-update=true` ("Update
  automatically" in the container form) are pulled and recreated after a scheduled image check
  finds a newer image; a log of updates is under Settings → Image updates (#54).
- Guards for automatic updates: a minimum time since a new image appeared, and approval when more
  updates than a threshold (5 by default) are due at once (#56).
- Notifications: webhook, Slack, Discord, Telegram, ntfy, Gotify and email channels under
  Settings → Notifications, each receiving the events it subscribes to: new images, automatic
  updates, crashed containers and failed operations (#86, #96).
- Reverse proxy mode: `--trusted-proxies` honors `X-Forwarded-For`, `-Proto` and `-Host` from the
  given addresses, so client addresses, login rate limiting and `Secure` cookies work behind
  Caddy, Traefik or nginx; setup examples in docs/reverse-proxy.md (#112).
- Audit log: every change, terminal session, denied request and login with user, client address
  and result, filterable and exportable as CSV under Audit log; kept for `--audit-retention`
  (90 days by default) (#79).
- Two-factor authentication: TOTP authenticator apps with QR setup and ten backup codes, an
  option to require it for every user, reset by administrators, and `nerdui admin reset-mfa` for
  the last administrator (#75).
- Let's Encrypt certificates: `--tls-acme-domains` gets and renews a trusted certificate over
  TLS-ALPN-01 (port 443) or HTTP-01 (`--tls-acme-http :80`), with the self-signed certificate as
  fallback and a warning in the UI while issuance fails (#113).
- Git stacks: create a stack from a Git repository ("From Git" on the Stacks page), pull it with
  an optional redeploy, and keep `.env` local; tokens and SSH keys for private repositories,
  including generated deploy keys, are saved under Settings → Git credentials (#37, #93).
- Automatic updates of Git stacks: a push webhook for GitHub, GitLab, Gitea or CI, and polling
  of the repository, either announce new commits (`git.update` notification) or pull and
  redeploy the stack where it runs (#38, #39).
- Incoming webhooks: secret URLs under Settings → Incoming webhooks that pull images and
  redeploy, or restart, a stack or container, e.g. from CI after an image was published (#85,
  #91).
- Operations on one stack service: start or stop, restart, and pull its image and recreate it,
  from the service's menu on the stack page, without touching the other services or its
  dependencies (#29).
- Container processes: a Processes tab on the container page lists PID, user, state, CPU,
  memory, start time and command, read from the host's /proc (#20).
- Image history: History in an image's menu lists its build steps with creation time and layer
  sizes, like `nerdctl image history`; it also works in read-only mode (#47).

### Fixed

- Pulling images and deploying a stack (also automatic updates and webhooks) now recreates the
  containers whose image changed: `nerdctl compose up` alone kept containers on the old image
  when only the tag's target changed (ADR-0042).

### Upgrade notes

- Database migrations 7 (automatic update log), 8 (when new images were first seen), 9
  (notification channels), 10 (audit log), 11 (two-factor authentication), 12 (Git stacks), 13
  (automatic updates of Git stacks) and 14 (incoming webhooks) are applied on start.

## [0.1.1] - 2026-11-19

A fix for published ports of stopped containers, container editing and updating, and image
update checks.

### Added

- **Image updates:** nerdui checks whether the tags of images used by containers point to a newer
  image in the registry (one HEAD request per tag, not counted as a pull by Docker Hub) and marks
  them in the containers, images and stacks lists. Checks run on a schedule set in Settings →
  Image updates (off, 1, 6, 12 or 24 hours; every 6 hours by default) and on request with
  "Check for updates". Nothing is pulled or recreated automatically (#53, ADR-0030).
- **Container creation:** an Advanced section sets more networks, a static IPv4 address,
  privileged mode, added and dropped capabilities, devices, DNS servers and extra `/etc/hosts`
  entries, each validated and passed as its own `nerdctl create` argument (#18).
- **Edit and update containers:** Edit on a container's page opens the create form with its
  current settings; saving recreates it under the same name, optionally pulling the image first
  (an update). The old container is renamed and removed only after the new one is created and
  started; otherwise it is restored. Containers of stacks and containers with settings the form
  cannot carry over are not recreated, with the reasons shown (#18, ADR-0031).

### Fixed

- Stopping or restarting a container from nerdui now releases its published host ports, as
  `nerdctl stop` does; before, a stopped container kept them until it was removed.

### Upgrade notes

- Database migration 6 (image update results) runs automatically at start, with a backup.
- A container stopped from nerdui 0.1.0 may still hold its published ports: press Stop on it
  again after upgrading (or run `nerdctl stop` on it) to release them.

## [0.1.0] - 2026-11-18

First stable release (MVP): a web UI for one host's containerd and nerdctl. It contains everything
from the pre-releases below; no functional changes since 0.1.0-rc.1:

- containers with logs, stats (with Prometheus history), web terminal and creation form;
- images, registries, volumes, networks, ports and prune;
- compose stacks: list, adopt, edit, deploy, logs;
- overview dashboard, namespaces, events with history, system information;
- users, API keys, OpenAPI documentation, per-user preferences.

Every release is installed on clean amd64 and arm64 hosts and measured against the
non-functional requirements ([docs/nfr.md](docs/nfr.md)).

### Known limitations

- One host per nerdui instance; multiple environments and remote agents are planned (#69, #70).
- Every user is an administrator; roles are planned (#78).
- Rootless containerd is not supported.
- The container image is experimental (#145); install the binary with systemd.

### Upgrade notes

- From 0.1.0-rc.1: no changes. From earlier pre-releases, read their upgrade notes; database
  migrations run automatically at start, with a backup.

## [0.1.0-rc.1] - 2026-11-18

Release candidate: namespace management, a faster image list and release-readiness checks.

### Added

- **Namespaces:** a Namespaces page lists the environment's containerd namespaces with their
  containers, images and volumes, creates namespaces and removes empty ones. Removal is refused
  while a namespace holds containers, images, volumes, user-defined networks or containerd data;
  well-known namespaces (`default`, `k8s.io`, `moby`, `buildkit`) and the environment's default
  need the name typed. New permissions `namespaces:read` and `namespaces:write` (#195).

### Changed

- The image list is faster with many images: platforms and sizes are computed once per image
  digest and reused for 5 minutes; pulls, removals and prunes through nerdui refresh them at
  once (ADR-0029).

### Upgrade notes

- No database migration.
- Every release is now installed on clean amd64 and arm64 hosts and measured against the NFRs
  ([docs/nfr.md](docs/nfr.md)); `scripts/nfr-bench.sh` measures your own host.

## [0.1.0-beta.1] - 2026-11-16

Overview dashboard, API keys with API documentation, and per-user preferences.

### Added

- **API documentation:** an API page (also at `/api/docs`) documents every endpoint from the
  server's own specification: grouped by area, with the permission it needs, parameters, body and
  responses, and a curl example. The specification is served at `/api/v1/openapi.yaml` and
  `/api/v1/openapi.json` for Postman, Insomnia or client generators (#87).
- **Dashboard:** the Overview page shows the host's containers by state (running, paused,
  stopped, unhealthy), stacks, images, volumes and networks across namespaces (with a breakdown
  per namespace), the size of the images (volume sizes on request) and the free space of the
  filesystems holding containerd's and nerdctl's data, the running containers using most CPU and
  memory (refreshed every 5 s while the page is open) and the recent events (#63).
- **API keys:** scripts and integrations call the API with `Authorization: Bearer <key>`. Keys
  are created from the user menu (API keys), act as their user, can be read-only and expire; the
  key is shown once and only its hash is stored. Keys cannot change the password or manage keys.
  Administrators see and revoke any user's keys on the Users page; a disabled user's keys stop
  working (#87, ADR-0028).
- **Preferences:** each user's interface settings are saved to their account and follow them
  across browsers: theme, date format (relative, local or ISO; the other forms show on hover),
  auto-refresh of lists every 5–60 s in addition to live events, and the visible columns of the
  containers and images tables (a Columns button above them). Open them from the user menu
  (Preferences) (#90).

### Changed

- The theme switch saves the choice to the user's preferences instead of the browser. The
  containers table shows creation times in the chosen date format (relative by default) (#90).

### Upgrade notes

- Two database migrations (API keys, user preferences) run automatically at start; back up the
  data directory before upgrading, as usual.
- The theme was kept in the browser; after the upgrade it starts at "System" until chosen again
  (it is then saved to the account).
- API keys travel as bearer tokens: call the API over HTTPS when using keys from other hosts.

## [0.1.0-alpha.5] - 2026-11-16

Compose stacks: list, adopt, edit, deploy and logs.

### Added

- **Stacks:** a Stacks page lists compose projects of the selected namespace with their status
  (running, partial, stopped, unknown): directories with a compose file in the stacks directory,
  and projects started with `nerdctl compose` elsewhere (shown as unmanaged). A stack page shows
  its services and containers, including containers of services no longer in the compose file
  (#24).
- **Adopt existing projects:** compose projects in `--stacks-scan-dirs` (two levels deep) are
  offered for adoption, and any directory can be entered. A project is adopted in place (its
  directory is registered; "Forget" removes the registration and keeps the files) or by copying
  its compose and .env files into the stacks directory — refused when the project uses other
  files of its directory, such as `./data` bind mounts. Projects are loaded like
  `nerdctl compose` without `-f`, including `compose.override.yaml` (#25).
- **Stack operations:** Deploy (optionally pulling images first or removing orphan containers),
  Stop, Start, Restart, Pull and Down run the host's `nerdctl compose` in the stack directory as
  background jobs; their output streams live in the Jobs panel and the job shows nerdctl's exit
  code. One operation per stack runs at a time. Down can also remove the stack's volumes after
  typing the stack name (#28, #31, ADR-0026).
- **Stack editor:** the stack page has tabs for its compose file and `.env`, edited with YAML
  highlighting, search, folding and completion of keys and values from the Compose schema of
  this build. The project is checked as `nerdctl compose` loads it while typing, with the error at
  its line; saving shows the diff, keeps the previous file as `.bak`, refuses to overwrite a file
  changed on disk or to save during an operation, and can deploy right away. **New stack**
  creates a stack in the stacks directory with a starter compose file (#26, ADR-0027).
- **Stack logs:** a Logs tab on every stack merges the logs of its containers by time, with a
  colored service label per line; services can be hidden, lines filtered or searched (text or
  regular expression), with timestamps, stdout/stderr selection and live follow. Reconnecting
  resumes each container where it stopped; containers created by a deploy are picked up (#30).

### Upgrade notes

- No database migration.
- Stack operations run the host's `nerdctl compose` (ADR-0026); the environment must not be in
  read-only mode to deploy. Editing and adopting stacks only need the stacks directory
  (`--stacks-dir`, default `<data-dir>/stacks`).
- `--stacks-scan-dirs` (comma-separated) makes existing compose projects on the host appear in
  the "Adopt existing" dialog.

## [0.1.0-alpha.4] - 2026-11-16

Volumes, networks and ports.

### Added

- **Volumes:** a Volumes page lists nerdctl's volumes with the containers that use them, labels
  and creation time; sizes are calculated on request. Volumes can be created with labels and
  removed when no container (running or stopped) uses them; removal asks to type the volume
  name, because the data is deleted (#57).
- **Networks:** a Networks page lists CNI networks with driver, subnet, gateway and the
  containers attached to them with their addresses. Bridge (optionally internal), macvlan and
  ipvlan networks are created with the host's `nerdctl network create` (subnet, gateway, IP range,
  parent interface, labels); a network is removed like `nerdctl network rm`, with a warning about
  stopped containers that use it (#60, ADR-0024).
- **Ports:** a Ports page lists the published and exposed ports of the containers of all
  namespaces and highlights conflicts: a host port used by several containers (a stopped one
  cannot start) or already bound by a host process (#62).

### Upgrade notes

- No database migration.
- Creating networks runs the host's `nerdctl network create`, like creating containers; the
  environment must not be in read-only mode.
- The Ports page compares host sockets only when nerdui runs as a binary on the host; in a
  container it shows conflicts between containers only.

## [0.1.0-alpha.3] - 2026-11-15

Metrics history from Prometheus and fixes found on the first real host.

### Added

- **Metrics history:** with a Prometheus server that scrapes containerd's built-in metrics, the
  Stats tab shows CPU, memory, block I/O and PIDs for the last 1 h, 6 h, 24 h or 7 days, also
  for stopped containers. The connection (URL, basic or bearer authentication, connection test)
  is set per environment on the new Settings page; see the deployment guide (#176).

### Fixed

- Registries: a login nerdctl stores under several keys (for port 443 with and without the
  port) is shown as one registry with its aliases; logging out says that all of them are
  removed, as `nerdctl logout` does.
- Jobs: the expanded job's output fills the free height of the panel instead of half of it, and
  can be opened full screen; Escape closes only the full-screen view, not the panel.
- Navigation: Overview is highlighted in the menu when the URL carries a namespace (`?ns=`).
- Container stats: charts always show a five-minute window ending now instead of stretching
  while the history fills up; the time axis is a 24-hour clock (HH:MM) with ticks on whole
  minutes, and the legend shows the time of the point as HH:MM:SS.

### Upgrade notes

- No database migration; the Prometheus connection is stored in the existing settings table.
- The metrics history is optional: enable containerd's `[metrics]` endpoint, scrape it with
  Prometheus and configure the connection on the environment's Settings page (see the
  deployment guide).

## [0.1.0-alpha.2] - 2026-11-13

Images, registries, background jobs, events, stats, terminal and creating containers.

### Added

- **New container:** a form for image, name, command, ports, environment (secret values masked),
  volumes and mounts, network, limits, restart policy, labels and more; it shows the equivalent
  `nerdctl run` command and creates the container with the host's nerdctl as a background job,
  pulling the image first when needed (#17).
- **Container stats:** a Stats tab with live CPU, memory (used / limit), network and block I/O
  rates and PIDs, sampled like `nerdctl stats` every 1–5 s while the tab is open, with charts of
  the last five minutes (#16).
- **Terminal:** a Terminal tab on the container page opens a shell (bash or sh, or any command)
  in a running container as a chosen user and directory, with resize; the process ends with
  the session. `--disable-exec` turns it off (#15, ADR-0022).
- **Events:** feed of containerd events (container and task changes, exits with status, OOM,
  images, containerd connection) with filters by kind, object and namespace; recorded in the
  database for `--events-retention` (default 7 days) (#65, ADR-0021).
- **Images:** list of the namespace's images with the number of containers using each, unpacked
  and downloaded size, platforms and creation time; search, used/unused filter and sorting
  (#42).
- **Pull images** from the Images page for the host platform, another one or all platforms,
  with live progress as in the terminal (#43).
- **Image actions:** tag, push (as a background job, with the host's registry credentials) and
  remove, one by one or selected images at once, with a force option for images used by
  containers (#44).
- **Registries:** log in to and out of registries from the UI; logins are verified by the
  registry and stored in the host's docker config, shared with `nerdctl login`, and used for
  pulls and pushes (#51, ADR-0019).
- **Clean up:** remove stopped containers, dangling or all unused images, unused networks and
  build cache of a namespace as a background job, with an estimate of what goes; volumes are not
  touched (#52, ADR-0020).
- **Background jobs:** long operations run in the background; the header shows running jobs and
  the Jobs panel lists recent ones with their output and a Cancel button (#126, ADR-0018).

### Fixed

- A client subscribing while the containerd event subscription (re)connects no longer receives
  the "connected" state twice.

### Upgrade notes

- The database gets migration 3 (event history); nerdui backs it up before migrating.
- New settings: `--events-retention` (default `168h`, `0` disables the event history) and
  `--disable-exec` (turns off the web terminal).
- Every user can open a terminal in running containers until roles exist (#78); use
  `--disable-exec` if that is not wanted.

## [0.1.0-alpha.1.1] - 2026-11-12

### Fixed

- Choosing a namespace no longer switches to the Overview page: it stays on the current page,
  the Containers menu link keeps it, and the last choice is remembered per environment in the
  browser. The host-wide Overview has no namespace selector (#160).

## [0.1.0-alpha.1] - 2026-11-12

First preview release: manage containers on one Linux host with containerd and nerdctl.

### Added

- **Containers:** list with live updates from containerd events, search (name, image, compose
  project), state filter, sorting, grouping by compose project and namespace selection (#10).
- **Container actions:** start, stop, restart, kill, pause, unpause and remove, also as bulk
  actions on selected containers, with confirmation for destructive ones (#11, #12).
- **Container page:** overview (command, state, restart policy, ports, environment, mounts,
  networks, labels) and the full `nerdctl inspect` JSON with folding, search and copy (#13).
- **Logs:** live stream with follow, last N lines, timestamps, stdout/stderr selection, ANSI
  colors, text or regex filter with highlighted matches, and download (#14).
- **Overview:** containerd, nerdctl and nerdui versions; host (OS, kernel, CPUs, memory, cgroup),
  runtime components (runc, BuildKit, CNI), snapshotters, warnings and containerd plugins (#66).
- **Users:** first administrator created with a one-time setup token from the log; more users
  with temporary passwords that must be changed at the first sign-in; disable, enable and delete
  accounts; change your own password (#74, #121).
- **Security:** HTTPS on port 9443 with a generated self-signed certificate or your own;
  server-side sessions, CSRF protection, login rate limiting; per-action authorization
  (#120–#122).
- **Compatibility checks:** nerdui is read-only when the host nerdctl does not match its build;
  unsupported containerd versions show a warning (#127).
- **Builds for nerdctl 2.4 and 2.3:** release archives and images carry the nerdctl minor in
  their name (`nerdui_<version>_nerdctl2.3_linux_amd64.tar.gz`, `:<version>-nerdctl2.3`). The
  2.4 build supports containerd 2.3 and 2.4, the 2.3 build containerd 2.3 (ADR-0017).
- **Operations:** single static binary with the UI embedded, systemd unit, configuration by flags
  or `NERDUI_*` variables, SQLite state in the data directory with automatic backups before
  migrations, `nerdui healthcheck` and `nerdui admin reset-password` (#118, #119, #137).
- Licensed under AGPL-3.0-only; "Source code" link in the UI, third-party licenses shipped with
  releases; archives and images signed with cosign, with SBOMs.

### Known limitations

- Only containers: images, volumes, networks, stacks and the web terminal come in later
  releases.
- Every user is an administrator; roles are planned (#78).
- The container image is experimental (#145); install the binary with systemd.

[Unreleased]: https://github.com/pessom/nerdui/compare/v0.8.0-rc.1...HEAD
[0.8.0-rc.1]: https://github.com/pessom/nerdui/compare/v0.7.1...v0.8.0-rc.1
[0.7.1]: https://github.com/pessom/nerdui/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/pessom/nerdui/compare/v0.3.0...v0.7.0
[0.7.0-rc.1]: https://github.com/pessom/nerdui/compare/v0.6.0-rc.1...v0.7.0-rc.1
[0.6.0-rc.1]: https://github.com/pessom/nerdui/compare/v0.5.0-rc.1...v0.6.0-rc.1
[0.5.0-rc.1]: https://github.com/pessom/nerdui/compare/v0.4.0-rc.1...v0.5.0-rc.1
[0.4.0-rc.1]: https://github.com/pessom/nerdui/compare/v0.3.0...v0.4.0-rc.1
[0.3.0]: https://github.com/pessom/nerdui/compare/v0.3.0-rc.1...v0.3.0
[0.3.0-rc.1]: https://github.com/pessom/nerdui/compare/v0.3.0-alpha.6...v0.3.0-rc.1
[0.3.0-alpha.6]: https://github.com/pessom/nerdui/compare/v0.3.0-alpha.5...v0.3.0-alpha.6
[0.3.0-alpha.5]: https://github.com/pessom/nerdui/compare/v0.3.0-alpha.4...v0.3.0-alpha.5
[0.3.0-alpha.4]: https://github.com/pessom/nerdui/compare/v0.3.0-alpha.3...v0.3.0-alpha.4
[0.3.0-alpha.3]: https://github.com/pessom/nerdui/compare/v0.3.0-alpha.2...v0.3.0-alpha.3
[0.3.0-alpha.2]: https://github.com/pessom/nerdui/compare/v0.3.0-alpha.1...v0.3.0-alpha.2
[0.3.0-alpha.1]: https://github.com/pessom/nerdui/compare/v0.2.0...v0.3.0-alpha.1
[0.2.0]: https://github.com/pessom/nerdui/compare/v0.2.0-alpha.2...v0.2.0
[0.2.0-alpha.2]: https://github.com/pessom/nerdui/compare/v0.2.0-alpha.1...v0.2.0-alpha.2
[0.2.0-alpha.1]: https://github.com/pessom/nerdui/compare/v0.1.1...v0.2.0-alpha.1
[0.1.1]: https://github.com/pessom/nerdui/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/pessom/nerdui/compare/v0.1.0-rc.1...v0.1.0
[0.1.0-rc.1]: https://github.com/pessom/nerdui/compare/v0.1.0-beta.1...v0.1.0-rc.1
[0.1.0-beta.1]: https://github.com/pessom/nerdui/compare/v0.1.0-alpha.5...v0.1.0-beta.1
[0.1.0-alpha.5]: https://github.com/pessom/nerdui/compare/v0.1.0-alpha.4...v0.1.0-alpha.5
[0.1.0-alpha.4]: https://github.com/pessom/nerdui/compare/v0.1.0-alpha.3...v0.1.0-alpha.4
[0.1.0-alpha.3]: https://github.com/pessom/nerdui/compare/v0.1.0-alpha.2...v0.1.0-alpha.3
[0.1.0-alpha.2]: https://github.com/pessom/nerdui/compare/v0.1.0-alpha.1.1...v0.1.0-alpha.2
[0.1.0-alpha.1.1]: https://github.com/pessom/nerdui/compare/v0.1.0-alpha.1...v0.1.0-alpha.1.1
[0.1.0-alpha.1]: https://github.com/pessom/nerdui/releases/tag/v0.1.0-alpha.1
