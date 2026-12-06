# 0064. Files inside containers

- **Status:** Accepted
- **Date:** 2026-12-06

## Context

#21 asks to browse a container's files, download them and upload new ones. nerdui already
browses volumes read-only (ADR-0045) through `os.Root` on the volume's directory. A container's
filesystem differs: it is an overlay plus bind mounts and volumes, and images are full of
absolute symlinks (`/bin -> /usr/bin`, `/etc/alternatives/...`). `os.Root` treats an absolute
symlink as an escape, so most of a container would be unreachable, while resolving paths on the
host's view naively lets a symlink in the container reach the host's files.

## Options considered

- **`nerdctl cp` and `exec ls`**: `ls` and `tar` are missing from distroless and scratch images,
  output parsing is fragile, and `cp` needs a temporary directory on the host.
- **The snapshot's mount on the host**: does not include the container's volumes and bind mounts,
  and needs mounting stopped containers' snapshots.
- **`/proc/<pid>/root` with paths resolved like `chroot`**: the running container's own view,
  volumes included; `openat2(RESOLVE_IN_ROOT)` keeps absolute symlinks and `..` inside it, as the
  container sees them. nerdui runs on the host as root (ADR-0003), like `nerdctl cp`, which uses
  the same path.

## Decision

- Running (or paused) containers only, through `/proc/<pid>/root` of the task's init process.
  Paths are resolved with `cyphar/filepath-securejoin`'s `pathrs-lite` (`OpenInRoot`,
  `RESOLVE_IN_ROOT`), already a dependency of containerd; a resolved directory is opened as an
  `os.Root` through its `/proc/self/fd` link, so listings and archives reuse the volume code and
  cannot leave it.
- `GET .../containers/{id}/files`, `/files/preview`, `/files/download` (a file, or a directory as
  `.tar.gz` with symlinks as links and without kernel pseudo filesystems such as /proc and /sys),
  and `POST .../files/upload` (multipart, files of up to 2 GiB into a directory).
- Uploads are written by the host's root with mode 0644 and replace only regular files: a
  symlink is not followed (`O_NOFOLLOW`), pipes and devices are refused before opening, and a
  failed upload leaves no partial file.
- Reading or writing a container's files gives what a shell in it gives: they need
  `containers:exec`, the terminal's permission (ADR-0058), and `--disable-exec` turns them off.
  Uploads are audited like other changes; listings, previews and downloads are reads and are
  not recorded (only a WebSocket with this permission is a terminal session for the log).
- The UI shows a Files tab on the container page, with the volume browser's component.

## Consequences

- Stopped containers cannot be browsed; their volumes still can (ADR-0045).
- Uploaded files belong to root in the container (or to the mapped root with user namespaces):
  a process running as another user may not write them.
- nerdui in a container (experimental image) needs the host's PID namespace for this, as for
  the terminal.
