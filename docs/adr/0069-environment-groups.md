# 0069. Environment tags and groups

- **Status:** Accepted
- **Date:** 2026-12-10

## Context

With remote environments (ADR-0062) one server manages many hosts. #103 asks to group them by
hand or by tags, so that later work acts on a group at once: deploying a stack to every host of
a group (#104), scripts on a schedule (#105), configuration files (#106).

## Options considered

- **Only static groups** (a list of environments): simple, but every new host has to be added
  to each of its groups by hand.
- **Only tags**, with operations taking a tag expression: no second concept, but a saved,
  named target is clearer in forms and in the audit log, and a typo in a tag targets nothing.
- **Both** (chosen): tags on environments; a group is either *static* (chosen environments) or
  *dynamic* (environments with its tags, any or all of them). Operations target a group.
- **Key-value labels** with selectors (like Kubernetes): more expressive, but heavier to edit
  and explain. Tags may still look like `region=eu`; matching is by the whole tag.

## Decision

- Every environment, `local` included, has up to 20 tags: lowercase letters, digits and
  `. _ : = -`, at most 63 characters. Uppercase is lowercased and duplicates are dropped.
  `PUT /api/v1/environments/{env}/tags` replaces them; environments list their `tags`.
- Groups have a unique name (ignoring case), an optional description and a kind:
  - `static`: the chosen environment IDs (at most 500);
  - `dynamic`: one or more tags, and `matchAll` (every tag, or any of them).
- `GET /api/v1/environment-groups` and `/environment-groups/{id}` return each group with its
  current `members`, resolved when asked: a host tagged later joins its dynamic groups at once.
- Tags and groups live in the server's database (migration 26), as environments do. Tags and
  members name environments by ID without a foreign key, since `local` is not stored; removing
  an environment removes its tags and its memberships. Agents do not know about groups.
- Reading needs `system:read`, like the list of environments; changes need
  `environments:write` (ADR-0058) and are recorded in the audit log.
- The **Environments** page gets a *Tags* column with an editor, and a *Groups* tab.

## Consequences

- Operations on groups (#104–#106) resolve the members when they start, and report each
  environment separately: offline or incompatible members fail without stopping the others.
- A dynamic group may be empty; an operation on it does nothing and says so.
- Groups do not limit access: roles still apply to all environments (ADR-0058).
