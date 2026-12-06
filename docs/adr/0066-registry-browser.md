# 0066. Browsing registries

- **Status:** Accepted
- **Date:** 2026-12-06

## Context

#50 asks to search Docker Hub or a connected registry and browse tags (date, size) before
pulling; #94 to browse repositories and tags of a registry, delete tags and retag. nerdctl has
no search or tag commands. Registries speak the distribution API (`/v2/`); Docker Hub has its own
search and tag API on hub.docker.com, and does not allow deleting through `/v2/`.

The host keeps the registry logins (ADR-0019), hosts.d and insecure-registry settings that
nerdctl uses, so browsing must happen where they are: on the host of the environment, or its
agent (ADR-0062).

## Options considered

- **A registry client library** (e.g. go-containerregistry): a large dependency that would
  bring its own credential and TLS handling next to nerdctl's.
- **Shelling out to tools** (`skopeo`, `crane`): not installed on hosts.
- **containerd's registry hosts and authorizer** (chosen): `dockerconfigresolver` builds the
  same hosts as `nerdctl pull` (credentials, hosts.d, TLS, mirrors); their authorizer answers
  the registry's bearer or basic challenges. nerdui adds a few `/v2/` requests.

## Decision

- Under `/api/v1/environments/{env}/registries/browse/...`: search repositories, list a
  repository's tags, read a tag (digest, media type, platforms, size, creation time), delete a
  tag and copy a tag to a new name. A remote environment answers through its agent.
- Docker Hub: search and tags come from hub.docker.com's public API (with last-updated dates and
  sizes, without credentials); tag details and retagging go to the registry. Deleting on Docker
  Hub is refused with a clear error: its `/v2/` does not allow it.
- Other registries: `/v2/_catalog` filtered by the query (many registries limit or disable it;
  then a repository can still be opened by its name) and `/v2/<name>/tags/list` (up to 1000
  tags); details are read per tag on request, which costs one manifest and one config request.
- Deleting a tag deletes its manifest by digest (`DELETE /v2/<name>/manifests/<digest>`), as
  the distribution API defines: every tag pointing to the same digest goes with it, which the UI
  says. Registries must allow deletes (`REGISTRY_STORAGE_DELETE_ENABLED=true` for
  `registry:2`); others answer `405`, shown as such. Retagging copies the manifest bytes under
  the new tag with their media type, without pulling layers.
- Searching and reading need `registries:read`; deleting and retagging change the registry and
  need `registries:write`, and are audited.
- Plain HTTP is used for registries nerdctl treats as insecure (`--insecure-registry`) and for
  localhost, as `nerdctl pull` does.

## Consequences

- Browsing works with the credentials the host already has; a registry the host is not logged
  in to is browsed anonymously.
- Hub's rate limits apply to the server's or agent's address; reading tag details counts as
  manifest requests, not pulls.
- Garbage collection of deleted layers stays the registry's job.
