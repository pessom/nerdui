# 0063. Metrics export for Prometheus

- **Status:** Accepted
- **Date:** 2026-12-06

## Context

#68 asks for metrics of the hosts, the containers and nerdui itself in a monitoring system.
nerdui already reads Prometheus for the metrics history of containers (ADR-0023): containerd
exposes per-container CPU, memory, I/O and network counters itself. What only nerdui knows is the
host's usage as nerdui samples it (ADR-0054), the inventory of every namespace (containers by
state, unhealthy containers, images, volumes, networks) and its own state (version, jobs, agents).
With remote environments (ADR-0062), hosts behind agents need the same metrics without a port
of their own.

## Options considered

- **OpenTelemetry (OTLP push)**: needs a collector and an SDK with many dependencies; Prometheus
  scrapes are what most home and small setups run, and OTel collectors scrape them too.
- **The Prometheus Go client**: a large dependency for a dozen gauges; its registry and
  collectors fit long-running counters, while these values are read on each scrape.
- **Re-exporting per-container metrics**: duplicates containerd's endpoint, with the cost of
  reading every container's cgroup on each scrape.
- **A public `/metrics`**: the inventory names containers and namespaces; nerdui keeps its API
  behind authentication.

## Decision

- `GET /api/v1/environments/{env}/metrics` returns the environment's metrics in the Prometheus
  text format (version 0.0.4): the host sample of ADR-0054 (`nerdui_host_*`, only where nerdui
  samples the host) and the inventory per namespace (`nerdui_containers{state}`,
  `nerdui_containers_unhealthy`, `nerdui_images`, `nerdui_images_size_bytes`, `nerdui_volumes`,
  `nerdui_networks`). Every series has an `environment` label. A remote environment's metrics
  come from its agent through the tunnel like any other request.
- `GET /api/v1/metrics` returns nerdui's own: `nerdui_build_info{version}`, `nerdui_jobs` by
  status, and `nerdui_environments` by kind and status (agents online, offline, incompatible).
- Both need `system:read`. Prometheus authenticates with an API key (ADR-0028) as a bearer
  token; with the self-signed certificate it pins nerdui's certificate as its CA.
- The text is written by a small writer in nerdui, without a new dependency. Values are read on
  each scrape; a scrape interval of 30 s to 60 s is recommended.

## Consequences

- One scrape job per environment (`metrics_path` per target), so a host's series disappear
  while its agent is offline, and `up` shows it.
- Per-container usage stays with containerd's endpoint; the guide shows both.
- OTLP can be added later by a collector scraping these endpoints.
