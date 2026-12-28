# Deployment

> [!WARNING]
> nerdui has root-equivalent access to the host. Bind it to localhost and put it behind an
> SSH tunnel or an authenticating TLS reverse proxy. See [SECURITY.md](../SECURITY.md).

## Requirements

- Linux `amd64` or `arm64`
- **nerdctl 2.4 or 2.3 installed on the host (required)** with CNI plugins, e.g. `nerdctl-full`.
  Every release has one build per nerdctl minor; the build's `major.minor` must match the host
  nerdctl, otherwise nerdui runs read-only ([ADR-0011](adr/0011-nerdctl-version-policy.md),
  [ADR-0017](adr/0017-builds-per-nerdctl-version.md)).
- containerd, supported and tested in CI per build; other versions work with an "unsupported"
  warning ([ADR-0012](adr/0012-containerd-version-support.md)):

  | nerdui build | containerd |
  | --- | --- |
  | `nerdctl2.4` | 2.3 (LTS), 2.4 |
  | `nerdctl2.3` | 2.3 (LTS) — nerdctl 2.3 itself supports containerd up to 2.3 |

  Containers created by nerdui use the host `nerdctl` binary for networking hooks and logging,
  exactly like CLI-created ones ([ADR-0003](adr/0003-nerdctl-binary-runtime-dependency.md))
- root privileges (rootful containerd/nerdctl; rootless is not supported yet)
- optional: BuildKit (`buildctl` and a running `buildkitd`, both in nerdctl-full:
  `systemctl enable --now buildkit`) to build images, see [Image builds](image-builds.md)

## Container

nerdui runs as a container that manages the **host's** containerd, like Portainer does for
Docker ([ADR-0084](adr/0084-container-mode.md)). The image is
`ghcr.io/pessom/nerdui:<version>-nerdctl<minor>` (multi-arch, distroless, signed with cosign,
SBOM attached), e.g. `0.8.0-nerdctl2.3`; `<version>` and `latest` are the build for the newest
nerdctl, `latest-nerdctl<minor>` follows stable releases of each build. Use the tag of the host
nerdctl's minor version.

```bash
VERSION=0.8.0
NERDCTL=$(nerdctl --version | grep -oE '[0-9]+\.[0-9]+' | head -1)   # 2.4 or 2.3
curl -fsSLO https://raw.githubusercontent.com/pessom/nerdui/v${VERSION}/deploy/docker/compose.yaml
sudo install -d -m 0700 /var/lib/nerdui        # otherwise the bind mount creates it with 0755
sudo NERDUI_TAG=${VERSION}-nerdctl${NERDCTL} nerdctl compose -f compose.yaml up -d
sudo nerdctl logs nerdui 2>&1 | grep setup_token
```

Settings are `NERDUI_*` variables in the `environment` of
[`compose.yaml`](../deploy/docker/compose.yaml); the UI listens on `127.0.0.1:9443` by default.
Verify the image signature before running it — see
[SECURITY.md](../SECURITY.md#verifying-releases).

**What the container gets.** nerdui passes host paths to containerd and nerdctl, so these are
mounted at the **same paths** as on the host:

| Mount / option | Why |
| --- | --- |
| `/run/containerd` | containerd socket |
| `/var/lib/containerd` | snapshots that nerdctl mounts |
| `/var/lib/nerdctl` | nerdctl names, logs, volumes (its `data_root`) |
| `/etc/cni`, `/var/lib/cni` | CNI network configs and IP addresses |
| `/usr/local/bin/nerdctl` (ro) | the host nerdctl: containers record its path for their hooks and log driver ([ADR-0003](adr/0003-nerdctl-binary-runtime-dependency.md)) |
| `/root/.docker` | registry logins shared with `nerdctl login` |
| `/var/lib/nerdui` | nerdui database, TLS certificate, stacks; relative bind mounts of stacks resolve to it |
| `--privileged`, `--net=host` | nerdctl networking and mounts, in the host network |
| `--pid=host` | the host's root filesystem is `/proc/1/root` (below) |

The rest of the host is used through `/proc/1/root`, without mounts: nerdctl reads the host's
`/etc/nerdctl/nerdctl.toml`; nerdui links the host's CNI plugin directory (e.g.
`/usr/local/libexec/cni` of nerdctl-full) and systemd's sockets into its container; the image's
`buildctl`, `systemd-run`, `systemctl`, `journalctl`, `iptables*`, `ip6tables*` and
`apparmor_parser` run the host's programs, and so do the host shell and host scripts. Image builds
use the host's BuildKit.

At start nerdui checks the mounts and stops with the list of missing ones (`nerdctl logs nerdui`).
Do not mount paths the host does not have: a bind mount creates them, and an empty `/opt/cni/bin`,
for one, hides the CNI plugins of nerdctl-full from nerdctl on the host.

**Other hosts.** Adjust `compose.yaml` when the host differs from nerdctl-full on a usual
distribution:

- nerdctl elsewhere than `/usr/local/bin` (`command -v nerdctl`, e.g. `/usr/bin/nerdctl` of
  a distribution package): mount it at its path.
- `data_root` in `nerdctl.toml`, or containerd's `root`, elsewhere: mount those paths instead
  of `/var/lib/nerdctl` and `/var/lib/containerd`.
- `--stacks-dir` outside the data directory, `--stacks-scan-dirs` and directories of stacks
  adopted in place: mount each at its path.
- Without systemd there are no healthcheck timers, as with the nerdctl CLI.

The image has no shell: its `sh` runs plain commands only, enough for the healthcheck of
`compose.yaml` (nerdctl runs healthchecks with `sh -c`). For a shell on the host, turn on the host
shell (`NERDUI_ENABLE_HOST_SHELL`).

**Upgrade:** set the new `NERDUI_TAG` and run `nerdctl compose -f compose.yaml up -d` again; the
database migrates at start. Restarting nerdui does not touch containers.

**From the binary to the container:** both keep their data in `/var/lib/nerdui`. Stop and disable
the service (`sudo systemctl disable --now nerdui`), then start the container.

**Uninstall:** `sudo nerdctl compose -f compose.yaml down` and — to delete all nerdui data —
`/var/lib/nerdui`.

## Binary with systemd

Release archives contain the binary and `deploy/systemd/` (unit and settings file). Archives
are named `nerdui_<version>_nerdctl<minor>_linux_<arch>.tar.gz`; pick the nerdctl minor of the
host (`nerdctl --version`).

```bash
VERSION=0.1.0
ARCH=amd64   # or arm64
NERDCTL=$(nerdctl --version | grep -oE '[0-9]+\.[0-9]+' | head -1)   # build for the host nerdctl: 2.4 or 2.3
curl -fsSLO https://github.com/pessom/nerdui/releases/download/v${VERSION}/nerdui_${VERSION}_nerdctl${NERDCTL}_linux_${ARCH}.tar.gz
tar -xzf nerdui_${VERSION}_nerdctl${NERDCTL}_linux_${ARCH}.tar.gz

sudo install -m 0755 nerdui /usr/local/bin/nerdui
sudo install -m 0644 deploy/systemd/nerdui.service /etc/systemd/system/nerdui.service
sudo install -m 0644 deploy/systemd/nerdui.env /etc/default/nerdui   # edit settings here
sudo systemctl daemon-reload
sudo systemctl enable --now nerdui

systemctl status nerdui
journalctl -u nerdui | grep setup_token   # one-time token for the first-run setup
```

Verify signatures before installing — see [SECURITY.md](../SECURITY.md#verifying-releases).

The unit runs nerdui as root after `containerd.service` (`Wants=`, so nerdui keeps running and
reconnects while containerd restarts), keeps state in `/var/lib/nerdui` (`StateDirectory`, mode
0700) and restarts it on failure. Settings live in `/etc/default/nerdui` as `NERDUI_*`
variables (see `nerdui --help`).

**Upgrade:** replace `/usr/local/bin/nerdui` and `sudo systemctl restart nerdui`. Containers are not
affected by restarting nerdui. When you upgrade the host nerdctl to another minor version, switch to
the matching nerdui build as well (ADR-0011, ADR-0017).

**Uninstall:** `sudo systemctl disable --now nerdui`, remove the unit, `/etc/default/nerdui`,
the binary and — to delete all nerdui data — `/var/lib/nerdui`.

## More hosts

One server can manage other hosts through nerdui agents, which connect to the server
themselves. See [Remote environments](remote-environments.md).

## HTTPS and certificates

nerdui serves **HTTPS on port 9443** by default ([ADR-0005](adr/0005-authentication-sessions-tls.md)).

- **Self-signed (default).** On first start nerdui generates an ECDSA certificate in
  `<data-dir>/tls/` for `localhost`, the hostname and all local IP addresses (valid 825 days,
  renewed automatically 30 days before expiry). Browsers show a warning on the first visit.
  The startup log prints the certificate's SHA-256 fingerprint — compare it with the one your
  browser shows before accepting:

  ```bash
  journalctl -u nerdui | grep sha256        # binary as a service
  sudo nerdctl logs nerdui | grep sha256    # container
  ```

- **Your own certificate.** `--tls-cert /path/fullchain.pem --tls-key /path/privkey.pem`. Files are
  re-read when they change (e.g. certbot renewals), no restart needed.
- **Let's Encrypt (ACME).** `--tls-acme-domains nerdui.example.com` (optionally
  `--tls-acme-email you@example.com`) gets and renews a certificate automatically
  ([ADR-0038](adr/0038-acme-certificates.md)). The domain must point to the host, and the CA must
  reach nerdui: either on **port 443** (TLS-ALPN-01; run nerdui with `--listen :443` or forward 443
  to it), or on **port 80** with `--tls-acme-http :80` (HTTP-01; this port also redirects to
  HTTPS). Try `--tls-acme-ca staging` first: Let's Encrypt limits failed attempts on production.
  Certificates and the account key are kept in `<data-dir>/tls/acme`. Other names (IP addresses,
  `localhost`) and the time until the first certificate arrives get the self-signed certificate;
  the UI shows a warning while issuance fails. Hosts without inbound ports (home networks) need
  your own certificate or a reverse proxy with DNS-01 instead.
- **Behind a reverse proxy** that terminates TLS (Caddy, Traefik, nginx): `--tls=false`, bind
  to localhost (`--listen 127.0.0.1:9443`) and trust the proxy (`--trusted-proxies 127.0.0.1,::1`).
  Never expose plain HTTP to the network. Examples: [reverse-proxy.md](reverse-proxy.md).

## First run and account recovery

- **Setup token.** Until the first admin exists, nerdui logs a one-time token
  (`"setup_token": "..."`, level WARN). The setup page asks for it, so only someone with access to
  the host's logs can create the admin. A new token is generated on every restart until setup is
  completed.
- **Sessions.** Server-side, cookie `nerdui_session` (HttpOnly, SameSite=Strict, Secure with TLS);
  idle timeout 24 h, absolute lifetime 30 days. Failed logins are rate limited per IP and per
  username (5 per minute, then blocks of 1–15 minutes) and logged.
- **Event history.** Containerd events are recorded in the database for the Events page; keep
  them for `--events-retention` (default `168h`, `0` disables recording).
- **Web terminal and container files.** Users with the `containers:exec` permission open a shell
  in running containers (Terminal tab) and browse, download and upload their files (Files tab,
  ADR-0064); sessions and uploads are logged. Start nerdui with `--disable-exec`
  (`NERDUI_DISABLE_EXEC=true`) to turn both off.
- **Host shell.** Off by default. With `--enable-host-shell` (`NERDUI_ENABLE_HOST_SHELL=true`),
  users with the `host:exec` permission (administrators) open a root shell on the host from the
  **Host shell** page (ADR-0065). Opening a session is logged, what is typed is not. On a
  remote host, set it in the agent's `/etc/default/nerdui`.
- **Scripts on the host.** The same switch allows *Script on the host* schedules and running a
  script once (ADR-0071): `/bin/sh -c` as root, with a timeout. Creating, changing, running and
  deleting them needs `host:exec` too; each run keeps the last 16 KiB of its output in the
  schedule's history.
- **Users.** Administrators add users, set temporary passwords, disable and delete accounts on
  the Users page (ADR-0016). A temporary password must be changed at the next sign-in. Every
  user is an administrator until roles are available.
- **Password reset.** `nerdui admin reset-password <user>` on the host prompts for a new password
  (or reads it with `--password-stdin`), enables the account if it was disabled and revokes that
  user's sessions. For the container image:
  `sudo nerdctl exec -it nerdui nerdui admin reset-password admin`.
- **Two-factor authentication.** Each user can turn on a TOTP authenticator app or add passkeys
  and gets ten one-time backup codes (account menu → Account security). Administrators can
  require it for every user under Server settings → Sign-in security, and reset it (the app, the
  passkeys and the codes) for a user on the Users page. If the only administrator lost both the
  second factor and the backup codes, run `nerdui admin reset-mfa <user>` on the host; it also
  revokes that user's sessions.
- **Passkeys.** A passkey (WebAuthn: the browser, a phone or a security key) is a second factor
  and signs in without a password too ("Sign in with a passkey"). Browsers offer passkeys only
  on a host name with a trusted certificate, or on `localhost`: not on an IP address or plain
  HTTP. A passkey is bound to the host name nerdui was opened by when it was added; behind a
  [reverse proxy](reverse-proxy.md) that is the public name.
- **Single sign-on.** Sign in with an OpenID Connect provider besides passwords: see
  [docs/sso.md](sso.md).
- **Audit log.** Changes, terminal sessions, denied requests and sign-ins are recorded with the
  user and client address (Audit log page); kept for `--audit-retention` (default `2160h`, `0`
  keeps everything).

## Backup and moving to another server

Server settings → Backup downloads nerdui's own data — users, settings, credentials, notification
channels, webhooks, stack variables with their key (`secret.key`), and the files of managed and
Git stacks — as an archive encrypted with a
password (at least 12 characters). Containers, images and volumes are not included
([ADR-0047](adr/0047-application-backup.md)).

Under Schedules, a *Backup of nerdui* schedule writes such archives to a directory on the host
(default `<data-dir>/backups`) or to a backup target — S3-compatible storage or a host
directory set up under Settings, as for volume backups — in its `nerdui-backups/` folder (#109),
and keeps the newest ones (7 by default). The systemd unit gives nerdui a private `/tmp`:
choose a directory elsewhere. Keep archives off the host: a backup target in S3 does that by
itself; to restore, download the archive from it first.

To restore, on the same or a new host with nerdui installed:

```bash
systemctl stop nerdui
nerdui admin restore nerdui-backup-20270301-100000.tar.gz.age   # asks for the password
systemctl start nerdui
```

- Pass `--data-dir` and `--stacks-dir` when they differ from the defaults; stack paths are moved
  to them. With `--secret-key-file`, pass it too.
- An existing database or stacks directory is only replaced with `--force`; the previous ones are
  kept as `<name>.before-restore-<time>`.
- Without nerdui, `age -d backup.tar.gz.age | tar tz` lists the archive.

## Volume backups

Settings → Volume backup targets adds a directory on the host or an S3 bucket (for MinIO and
other self-hosted servers, enable path-style addressing). The volumes page's Backups button
backs a volume up now, lists its archives and restores one; a *Backup of a volume* schedule
backs it up regularly and keeps the newest archives ([ADR-0050](adr/0050-volume-backups.md)).
Archives are `<namespace>/<volume>/<volume>-<time>.tar.gz`, plain tar.gz files that `tar xzf`
reads too. Choose *Stop containers* for databases, so their files are copied at rest.

## Stack variables and the secret key

Variables of stacks (Settings → Global variables, a stack's Variables tab) are encrypted in the
database with the key in `<data-dir>/secret.key`, created at the first start
([ADR-0049](adr/0049-stack-variables.md)). Keep it with the database: without it, stored
variables cannot be read and stacks that use them do not deploy. Backups of nerdui include it.
`--secret-key-file` (`NERDUI_SECRET_KEY_FILE`) keeps the key elsewhere, e.g. on another disk.

### External secret stores

Instead of storing a secret in nerdui, a variable can refer to a secret store (ADR-0079): add
the store under **Server settings → Secret stores** and give the variable a value such as

- `secret://vault/app/db#password`: key `password` of the KV secret `app/db` in HashiCorp Vault
  or OpenBao (token or AppRole sign-in, KV version 1 or 2, namespaces);
- `secret://bitwarden/0b6c5c4e-…`: the value of a Bitwarden Secrets Manager secret by its ID
  (`#note` for its note), read with a machine account's access token; set the identity and API
  URLs for the EU cloud (`https://identity.bitwarden.eu`, `https://api.bitwarden.eu`) or a
  self-hosted server.

The value is read when the stack is deployed, by the server, also for stacks of remote
environments: agents ask the server and never hold the store's credentials. A store can be
limited to some environments. *Check* on a store signs in and can read one secret to try a
reference. The reference itself is not secret: it shows in the UI and in Git backups.

## Deploy policy: allowed images

Under **Server settings → Deploy policy** an administrator can limit where images may come
from (ADR-0077): one entry per line, a registry (`ghcr.io`), a namespace (`ghcr.io/acme`) or a
repository (`nginx`, `registry.example.com:5000/app`), each with everything below it; `*`
matches within a path segment. An environment can have its own list instead of the global one,
for example only the company registry in production and anything on a test host.

nerdui then refuses to pull an image from another source, or to create a container or deploy a
stack with one, whoever or whatever asks: people, Git webhooks and automatic deploys, image
updates, group deploys and stacks as code. The error names the images that are not allowed.
What already runs is left alone. Agents get the list of their environment from the server when
they connect and whenever it changes.

Not covered: base images of image builds, images loaded from an archive, and `nerdctl` used
directly on the host.

### Options that give power over the host

Privileged mode, the host's network, PID or IPC, capabilities such as `SYS_ADMIN`, devices,
bind mounts of `/` or system paths (`/etc`, `/run`, containerd's and nerdui's data) and
unconfined AppArmor or seccomp make a container root on its host. Deploying them needs the
`containers:privileged` permission (ADR-0078), which the admin and editor roles have; custom
roles and API keys need it ticked. Without it — operators, webhooks, Git auto-deploys, image
updates — a deployment may only keep such options that already run: a stack whose new commit
adds `privileged: true` waits until someone with the permission deploys it. Under **Deploy
policy** these options can also be refused altogether, for every environment or one.

## Metrics history (Prometheus, optional)

The Stats tab of a container can show CPU, memory, block I/O and PIDs for the last hour up to a
week when a Prometheus server scrapes containerd's built-in metrics (#176, ADR-0023). nerdui only
reads from Prometheus; network traffic is not part of containerd's metrics.

1. Enable the metrics endpoint in `/etc/containerd/config.toml` and restart containerd (running
   containers keep running):

   ```toml
   [metrics]
     address = "127.0.0.1:1338"
   ```

   Check: `curl -s 127.0.0.1:1338/v1/metrics | grep -c '^container_cpu_usage_usec'`.

2. Add a scrape job to `prometheus.yml` and reload Prometheus:

   ```yaml
   scrape_configs:
     - job_name: containerd
       metrics_path: /v1/metrics
       static_configs:
         - targets: ["127.0.0.1:1338"]
   ```

3. In nerdui, open **Settings** of the environment, enter the Prometheus base URL (for example
   `http://127.0.0.1:9090`) and, if the server requires it, basic authentication or a bearer
   token. **Test connection** reports how many containers have metrics; **Save** turns on the
   periods on the Stats tab.

## Metrics for Prometheus

nerdui exports what it knows for a monitoring system (#68, ADR-0063), in the Prometheus text
format:

- `/api/v1/environments/<env>/metrics`: the host's usage as nerdui samples it
  (`nerdui_host_cpu_percent`, `nerdui_host_memory_used_bytes`, filesystems, network) and the
  inventory of every namespace (`nerdui_containers{state}`, `nerdui_containers_unhealthy`,
  images and their size, volumes, networks). A remote environment's come from its agent.
- `/api/v1/metrics`: nerdui itself (`nerdui_build_info`, `nerdui_jobs{status}`,
  `nerdui_environments{kind,status}`, which shows offline agents).

Per-container CPU, memory and I/O come from containerd's own endpoint (above). Both need the
`system:read` permission: create an API key for Prometheus (a role with `system:read`, such as
`viewer`, is enough) and save it in a file Prometheus can read. With nerdui's self-signed
certificate, give Prometheus the certificate (`/var/lib/nerdui/tls/cert.pem`) as its CA:

```yaml
scrape_configs:
  - job_name: nerdui
    scheme: https
    metrics_path: /api/v1/metrics
    authorization: { credentials_file: /etc/prometheus/nerdui.key }
    tls_config: { ca_file: /etc/prometheus/nerdui.pem }
    static_configs: [{ targets: ["nerdui.example:9443"] }]
  # One job per environment; add one for each remote environment, e.g. web-1.
  - job_name: nerdui-local
    scheme: https
    metrics_path: /api/v1/environments/local/metrics
    scrape_interval: 60s
    authorization: { credentials_file: /etc/prometheus/nerdui.key }
    tls_config: { ca_file: /etc/prometheus/nerdui.pem }
    static_configs: [{ targets: ["nerdui.example:9443"] }]
```

With `--base-path`, prefix the paths with it. Each scrape lists every namespace's containers,
images, volumes and networks: 30 to 60 seconds between scrapes is enough.

## AppArmor on Linux 7

On Linux 7 with AppArmor and `kernel.apparmor_restrict_unprivileged_unconfined=1` (the default of
Ubuntu 26.04), AppArmor denies signals between the processes of a container. Images whose
entrypoint switches user with `gosu` (MySQL, MariaDB, Percona, PostgreSQL and many others) then
never start: the container runs, its log stops after *Switching to dedicated user*, and `gosu`
spins at 100% CPU. Other programs that signal their own processes fail the same way:
Elasticsearch, Kibana and Logstash stop at boot (*Unable to attach entitlement agent*), and the
first start of InfluxDB cannot finish its setup. On Ubuntu, the host's own AppArmor profiles can
also apply inside containers: Mosquitto, for one, may only open files at the paths of the Debian
package (the built-in template uses them). nerdui shows a warning on the host's pages when it
finds these settings and the fixed profile below is not in force ([ADR-0060](adr/0060-host-warnings.md)).

Check the kernel log:

```bash
sudo dmesg | grep 'apparmor="DENIED" operation="signal"'
# ... profile="nerdctl-default" ... signal=rtmin+1 peer="nerdctl-default//&unconfined"
```

Ways out:

- **Upgrade nerdctl to 2.4.3 or later** (no 2.3 release has the fix) and nerdui to a build
  with nerdctl 2.4.3 packages (0.3.0-alpha.4 or later). Their `nerdctl-default` profile allows
  signals inside the container. The kernel keeps the profile that was loaded first, so replace
  the old one once after the upgrade; the next container start loads the new one:

  ```bash
  sudo nerdctl apparmor unload nerdctl-default   # or reboot the host
  ```

  Containers already hanging need a restart. The other ways out below work with any version.

- **Turn the restriction off** on the host. It also lifts Ubuntu's limit on unprivileged user
  namespaces, which hardens the host against local exploits, so weigh it first:

  ```bash
  echo 'kernel.apparmor_restrict_unprivileged_unconfined=0' | sudo tee /etc/sysctl.d/60-apparmor-containers.conf
  sudo sysctl --system
  ```

- **Run only the affected containers without AppArmor**: `--security-opt apparmor=unconfined`,
  or in a stack:

  ```yaml
  services:
    db:
      image: percona/percona-server:8.4
      security_opt: ["apparmor=unconfined"]
  ```

- **Stay on Linux 6** until nerdctl is upgraded.

## Health check

- `GET /healthz` returns `200 {"status":"ok"}` without authentication. With the default TLS it is
  served over **HTTPS** only (plain HTTP to the TLS port gets `400`):

  ```bash
  curl -k https://127.0.0.1:9443/healthz   # -k: self-signed certificate
  ```

- `nerdui healthcheck` performs the same probe and exits `0`/`1`; it reads the same `--listen`,
  `--tls`, `--data-dir`, `--tls-cert` and `NERDUI_*` settings as the server, so it works inside the
  (distroless) container without arguments — the compose example uses it as the container
  healthcheck. With TLS it trusts only the certificate nerdui serves from disk (pinned).
- containerd connectivity is reported by `GET /api/v1/version` (`runtime`, `error`) only for a
  signed-in user with the `system:read` permission; it is not meant for anonymous monitoring.
