# nerdui

Web UI for [nerdctl](https://github.com/containerd/nerdctl) / [containerd](https://containerd.io).

> **Status:** v0.1 (MVP), single host. Requirements: [`docs/requirements`](docs/requirements);
> changes: [CHANGELOG.md](CHANGELOG.md).

nerdui talks to containerd **directly over its gRPC socket** and uses nerdctl's Go packages, so
containers, images, networks and volumes managed from the UI stay fully compatible with the
`nerdctl` CLI. It ships as a **single static binary** with the web UI embedded.

> [!WARNING]
> Access to the containerd socket is equivalent to **root on the host**.
> Never expose nerdui to untrusted networks. See [SECURITY.md](SECURITY.md).

## Features

- **Containers:** list with filters and grouping by compose project, create, start/stop/restart,
  remove, inspect, logs, live stats with Prometheus history, web terminal.
- **Images, volumes, networks:** pull/push/tag/remove, volume sizes, CNI networks with
  attached containers, ports and conflicts, registry logins, prune.
- **Stacks:** compose projects from the stacks directory, adopted in place or cloned from Git
  repositories, an editor with validation, deploy/stop/down with live output, aggregated logs.
- **Host:** overview dashboard, namespaces, containerd events with history, system information.
- **Access:** users, API keys (optionally read-only), OpenAPI documentation in the UI, per-user
  preferences.
- **Automation:** procedures — chains of deploys, restarts, pulls, builds, host scripts and
  notifications over environments and groups — run by hand, on schedules or from webhooks.
- **Command line:** `nerduictl` for Linux, macOS and Windows: containers, logs, terminals, stack
  deploys and jobs from a terminal or CI ([docs/cli.md](docs/cli.md)).

## Quick start

On a Linux host with containerd and nerdctl (e.g. `nerdctl-full`), run nerdui as a container
that manages the host:

```bash
VERSION=0.1.0
NERDCTL=$(nerdctl --version | grep -oE '[0-9]+\.[0-9]+' | head -1)   # the host nerdctl: 2.4 or 2.3
curl -fsSLO https://raw.githubusercontent.com/pessom/nerdui/v${VERSION}/deploy/docker/compose.yaml
sudo install -d -m 0700 /var/lib/nerdui
sudo NERDUI_TAG=${VERSION}-nerdctl${NERDCTL} nerdctl compose -f compose.yaml up -d
sudo nerdctl logs nerdui 2>&1 | grep setup_token   # then open https://127.0.0.1:9443
```

The UI listens on localhost (`NERDUI_LISTEN` in `compose.yaml`): use an SSH tunnel or a reverse
proxy. Or install the binary as a systemd service, without a container:

```bash
VERSION=0.1.0 ARCH=$(dpkg --print-architecture)   # amd64 or arm64
NERDCTL=$(nerdctl --version | grep -oE '[0-9]+\.[0-9]+' | head -1)   # build for the host nerdctl: 2.4 or 2.3
curl -fsSLO https://github.com/pessom/nerdui/releases/download/v${VERSION}/nerdui_${VERSION}_nerdctl${NERDCTL}_linux_${ARCH}.tar.gz
tar -xzf nerdui_${VERSION}_nerdctl${NERDCTL}_linux_${ARCH}.tar.gz
sudo install -m 0755 nerdui /usr/local/bin/nerdui
sudo install -m 0644 deploy/systemd/nerdui.service /etc/systemd/system/nerdui.service
sudo install -m 0644 deploy/systemd/nerdui.env /etc/default/nerdui
sudo systemctl daemon-reload && sudo systemctl enable --now nerdui
journalctl -u nerdui | grep setup_token   # then open https://<host>:9443
```

Each release has one image and one archive per supported nerdctl minor version (2.4 and 2.3);
use the one that matches the host's nerdctl, otherwise nerdui is read-only. Verify the signature
first ([SECURITY.md](SECURITY.md#verifying-releases)). Details, mounts and upgrades:
[docs/deployment.md](docs/deployment.md).

## First run

On first start nerdui prints a one-time **setup token** to its log. Open the UI, enter the token and
create the admin account — this prevents anyone else on your network from claiming a fresh install.

```bash
journalctl -u nerdui | grep setup_token        # binary as a service
sudo nerdctl logs nerdui 2>&1 | grep setup_token  # container
```

Lost the admin password? On the host: `sudo nerdui admin reset-password admin` (add
`--data-dir` if you changed it). All sessions of that user are revoked.

## Configuration

Every flag has an environment variable `NERDUI_<FLAG>`; command-line flags take precedence.

| Flag | Env | Default | Description |
| ---- | --- | ------- | ----------- |
| `--listen` | `NERDUI_LISTEN` | `:9443` | Listen address |
| `--address` | `NERDUI_ADDRESS` | `/run/containerd/containerd.sock` | containerd socket |
| `--namespace` | `NERDUI_NAMESPACE` | `default` | Default containerd namespace |
| `--data-dir` | `NERDUI_DATA_DIR` | `/var/lib/nerdui` | nerdui state (database, TLS, stacks, Git clones); created with mode `0700` |
| `--stacks-dir` | `NERDUI_STACKS_DIR` | `<data-dir>/stacks` | Compose stacks managed by nerdui |
| `--stacks-scan-dirs` | `NERDUI_STACKS_SCAN_DIRS` | — | Comma-separated directories scanned for existing compose projects |
| `--nerdctl-path` | `NERDUI_NERDCTL_PATH` | `nerdctl` | Host nerdctl binary |
| `--skip-nerdctl-version-check` | `NERDUI_SKIP_NERDCTL_VERSION_CHECK` | `false` | Allow an unsupported nerdctl version |
| `--tls` | `NERDUI_TLS` | `true` | Serve HTTPS; `--tls=false` only behind a TLS-terminating reverse proxy |
| `--tls-cert` / `--tls-key` | `NERDUI_TLS_CERT` / `NERDUI_TLS_KEY` | self-signed in `<data-dir>/tls` | Your own PEM certificate and key (reloaded when the files change) |
| `--events-retention` | `NERDUI_EVENTS_RETENTION` | `168h` | How long the event history is kept; `0` disables it |
| `--disable-exec` | `NERDUI_DISABLE_EXEC` | `false` | Turn off the web terminal into containers and their Files tab |
| `--scanner-image` | `NERDUI_SCANNER_IMAGE` | pinned `aquasec/trivy` | Trivy image for vulnerability scans, e.g. a mirror ([ADR-0067](docs/adr/0067-image-scans.md)) |
| `--enable-host-shell` | `NERDUI_ENABLE_HOST_SHELL` | `false` | Allow a root shell on this host from the browser, and scripts on it, for users with `host:exec` ([ADR-0065](docs/adr/0065-host-shell.md), [ADR-0071](docs/adr/0071-host-scripts.md)) |
| `--no-local-environment` | `NERDUI_NO_LOCAL_ENVIRONMENT` | `false` | Manage remote environments only, without containerd on the server ([remote environments](docs/remote-environments.md)) |
| `--log-level` | `NERDUI_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

Subcommands: `nerdui serve` (default), `nerdui version`, `nerdui healthcheck`, `nerdui admin reset-password <user>`.

## Development

```bash
make deps          # install Go + npm dependencies
make build         # build web UI and binary -> bin/nerdui
make test          # unit tests (Go + web)
make lint          # golangci-lint, eslint, prettier, tsc
make help          # all targets
```

Details: [docs/development.md](docs/development.md).

## Documentation

- [Architecture](docs/architecture.md)
- [Development](docs/development.md)
- [Deployment](docs/deployment.md)
- [Notifications](docs/notifications.md)
- [Git stacks](docs/git-stacks.md)
- [Image builds](docs/image-builds.md)
- [Remote environments](docs/remote-environments.md)
- [Incoming webhooks](docs/webhooks.md)
- [Reverse proxy](docs/reverse-proxy.md)
- [Release process](docs/release.md)
- [NFR verification](docs/nfr.md)
- [API (OpenAPI)](api/openapi.yaml)
- [Architecture decision records](docs/adr)
- [Requirements & technical specification](docs/requirements)

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

nerdui is licensed under the [GNU Affero General Public License v3.0 only](LICENSE)
(`AGPL-3.0-only`).

- Using nerdui at home or in your organization, unmodified or modified, is free.
- If you run a **modified** version and let others use it over a network, you must offer them
  its source code (AGPL-3.0 section 13). The "Source code" link in the UI serves this purpose.
- A commercial license without AGPL obligations is available — contact the maintainer.

Contributions require signing the [CLA](CLA.md). Third-party licenses are listed in
[NOTICE](NOTICE) and shipped in release artifacts.
