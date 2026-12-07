# 0067. Vulnerability scans of images

- **Status:** Accepted
- **Date:** 2026-12-07

## Context

#48 asks to scan images for known vulnerabilities on demand and on a schedule, with a table of
findings, counts in the image list, exports and history. Scanners keep a vulnerability database
of several hundred MB that they update daily; nerdui should not need anything installed on the
host besides containerd and nerdctl (ADR-0003), and the same must work on agents (ADR-0062).

## Options considered

- **Trivy on the host**: simple to call, but an extra install on every host, and nerdui would
  depend on its version.
- **Trivy in a container reading containerd directly** (`--image-src containerd` with the
  socket mounted): no copy of the image, but a third-party container with the containerd socket
  is root on the host.
- **Grype**: comparable; Trivy covers OS and language packages alike and is more widely used.
- **Trivy in a temporary container reading a saved archive** (chosen).

## Decision

- A scan saves the image (one platform, like `nerdctl save`) to a directory under
  `<data-dir>/scans`, then runs `nerdctl run --rm` of the scanner image in the `nerdui`
  namespace with that directory mounted read-only and a cache volume (`nerdui-trivy-cache`) for
  the database: `trivy image --input … --format json --scanners vuln`. The archive is removed
  afterwards. The scanner gets no socket and no host path besides the archive.
- The scanner image is `aquasec/trivy` pinned by digest in nerdui; `--scanner-image` replaces it
  (a mirror, or another version). It is pulled into the `nerdui` namespace on first use.
- Results are stored per namespace and image: counts by severity and fixable, and the findings
  (ID, severity, package, installed and fixed versions, where found, title, link) as gzip JSON.
  The newest 10 scans of an image are kept. A failed scan is stored with its error.
- API: `POST .../images/scan` and `.../images/scan-all` start jobs (`images:write`, writable
  environment); `GET .../images/scans`, `.../images/scans/{id}` and `…/export?format=csv|json`
  read them (`images:read`, also in read-only mode). CSV cells that look like formulas are
  quoted.
- The `images.scan` schedule kind scans every image of a namespace (once per digest).
- UI: a Vulnerabilities column in the image list (critical and high counts of the newest scan,
  dimmed when the image changed since), and a dialog with the history, filters, exports and
  "Scan now"; "Scan all" on the Images page.

## Consequences

- The first scan downloads the scanner (about 200 MB) and its database (several hundred MB):
  hosts need Internet access, or a mirror through `--scanner-image` and Trivy's own settings.
- Saving an image needs free space under the data directory for one image at a time.
- The `nerdui` namespace appears among the namespaces; it holds only the scanner.
- Ignoring findings, notifications about new critical findings and blocking updates of
  vulnerable images (#55) are later work.
