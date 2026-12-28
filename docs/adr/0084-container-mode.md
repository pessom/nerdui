# 0084. nerdui in a container

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The container image was built on every release but had never run (#145). nerdui in a container
manages the host's containerd: it passes host paths to containerd and nerdctl, runs the host's
nerdctl binary (ADR-0003), and runs host programs itself (host shell and scripts, version
probes). The image is distroless: no shell, no host tools. A first run showed what breaks:

- nerdctl in the container chooses its CNI plugin directory, BuildKit and `nerdctl.toml` from the
  container's files, not the host's; network creation, port forwarding (`iptables`), healthcheck
  timers (`systemd-run`, D-Bus) and builds (`buildctl`) fail;
- nerdctl runs healthchecks with `sh -c`, so the healthcheck of the compose file failed;
- a bind mount creates missing host paths: mounting `/opt/cni/bin` on a nerdctl-full host
  created an empty directory there, which the host's nerdctl then chose over its real plugins.

## Options considered

- **Mount everything at the host paths**: needs to know each host's layout in the compose file,
  and every wrong guess creates directories on the host (the CNI case above).
- **Run nerdctl chrooted into the host root** (`/proc/1/root` with `--pid=host`): nerdctl sees the
  host's files, but its mounts fail: a mount does not cross into the host's mount namespace
  (`nerdctl create` mounts image snapshots).
- **Enter the host's mount namespace** (nsenter): `setns` of a mount namespace needs a
  single-threaded process, which Go is not without cgo.
- **Mount what is mounted from, reach the rest through `/proc/1/root`** (chosen).

## Decision

- The image sets `NERDUI_HOST_ROOT=/proc/1/root` (`--host-root`); the container runs with
  `--pid=host`, `--net=host` and `--privileged`.
- Paths that are mounted from or written to stay bind mounts at the same paths: containerd's
  socket and state, nerdctl's `data_root`, CNI configs and IP state, registry logins, nerdui's
  data, and the nerdctl binary, which runs in the container.
- Host programs that only read, run or connect run chrooted into the host root: the host shell
  and scripts, the version probes, `buildctl` for the builder status, CNI plugins for their
  versions. The image has links to nerdui for the host programs nerdctl runs
  (`hostroot.Programs`: `systemd-run`, `systemctl`, `journalctl`, `buildctl`, `iptables*`,
  `ip6tables*`, `apparmor_parser`); called by such a name, nerdui runs the host's program.
  Symbolic links of the host are resolved inside the host root, because an absolute target
  read through `/proc/1/root` leads to the container's root.
- nerdctl gets the host's configuration: `NERDCTL_TOML` points to the host's `nerdctl.toml`
  through `/proc/1/root` (the same file on the host, so healthcheck timers find it); the CNI
  plugin directory is chosen on the host the way nerdctl does and passed with `--cni-path`; at
  start nerdui links that directory and systemd's sockets (`/run/systemd`, `/run/dbus`) from the
  host root into its own container, without touching the host.
- The image's `sh` is a link to nerdui that runs a plain command (no shell syntax), enough for
  healthchecks such as `nerdui healthcheck`. A real shell (busybox) would bring GPL obligations
  into the image and is not needed: the host shell is the host's.
- At start nerdui checks that the host root is the host's (not the container's own root, i.e.
  `--pid=host` is set) and that each required path is the host's path mounted at the same place
  (same device and inode in both views); missing required mounts stop the start with the list.
- `deploy/docker/compose.yaml` mounts only paths a nerdctl host has, names the container
  `nerdui`, and picks the image with `NERDUI_TAG`. CI builds the release image of each
  nerdctl build on every pull request, starts it with the compose file and checks it end to end
  (`scripts/container-e2e.sh`). The container is the first installation method of the
  documentation; the binary with systemd stays the alternative.

## Consequences

- Hosts with nerdctl elsewhere than `/usr/local/bin`, or another `data_root`, adjust the mounts;
  the start check names what is missing.
- New host programs nerdctl starts to run need a link in the image (a test keeps the links and
  `hostroot.Programs` in sync).
- The image's `sh` is not a shell; images of users are not affected.
- Rootless containerd is still not supported.
