# 0068. Safe automatic updates

- **Status:** Accepted
- **Date:** 2026-12-07

## Context

#55 asks that automatic updates (ADR-0032, ADR-0033) scan the new image for vulnerabilities
before a container is replaced, and roll back to the previous image when the new container does
not become healthy within some seconds. Scans exist since ADR-0067; recreating a container
already restores the previous one when creating the new one fails.

## Options considered

- **Absolute thresholds** (no critical vulnerabilities at all): most images have some, so a
  threshold would block nearly every update and keep old, more vulnerable images running.
- **Compare with the current image** (chosen): an update is held back only when it makes things
  worse.
- **Roll back by recreating from the previous image**: the old image may be untagged by then,
  and a second recreate doubles the downtime. **Keep the previous container until the new one
  is verified** (chosen): recreating already parks it under another name; it is removed only
  after the check, and renamed back and started otherwise.

## Decision

- Two more settings per environment, next to the delay and the approval threshold:
  - **scan policy**: `off` (default), `critical` (block when the new image has more critical
    vulnerabilities than the current one) or `high` (more critical, or more high);
  - **health wait**: off (default), 30 s, 1, 2 or 5 minutes.
- With a scan policy, an update of a container scans the current image, pulls the new one and
  scans it; both scans are stored like any other (ADR-0067). A failed scan fails the update.
- With a health wait, the new container must become `healthy` when it has a healthcheck, or keep
  running the whole time without one; exiting or turning `unhealthy` ends the wait early. Until
  then the previous container is kept (stopped); on failure the new container is removed and the
  previous one gets its name back and is started.
- Updates held back by either check are logged as **blocked** and notified as failed
  automatic updates; the same digests are not tried again, a newer image is.
- Stacks are redeployed by compose (ADR-0040) and are not covered yet; the settings apply to
  containers.

## Consequences

- A scan of two images adds minutes to each update; it is opt-in.
- After a blocked scan the tag points to the new image locally, while the container keeps the
  previous one; recreating the container by hand uses the new image.
- The health wait adds its time to the downtime only when the new container fails; a working
  update is finished as soon as the container is healthy, or after the wait without a
  healthcheck.
