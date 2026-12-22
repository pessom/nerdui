# 0082. Action scripts

- **Status:** Accepted
- **Date:** 2026-12-22

## Context

#84 asks for user scripts that call nerdui's API, written in a built-in editor and run by hand,
on a schedule or from a webhook (Komodo Actions: TypeScript with a ready API client and type
hints). Procedures (ADR-0081) already run steps by hand, from schedules and from webhooks, as
their caller or owner, through the server's own API.

## Options considered

- **Language:** TypeScript on Deno (a runtime to install and sandbox), Starlark (little known),
  or **JavaScript interpreted in the server by goja** (chosen by the user): pure Go, no
  process, interruptible.
- **Where scripts live:** scripts as their own objects with their own triggers and permissions,
  or **a step of procedures** (chosen by the user): a procedure with one script step is an
  action script, and its triggers and owner are the procedure's.
- **Permissions:** what a script needs cannot be known before it runs. A list of permissions per
  step, or **the permissions of the user the run acts for, checked on every call** (chosen by
  the user), never including administration.

## Decision

- A step of kind `script` holds JavaScript (up to 64 KiB, checked for syntax when saved) and a
  timeout (10 minutes by default). It runs on the server with:
  - `nerdui.get|post|put|patch|delete(path, body)`: an API call, the path relative to
    `/api/v1` (or absolute under it); returns the JSON answer and throws on errors (the message
    names the status and the API's message);
  - `nerdui.wait(job)` (an answer with a job, a job or its ID) and `nerdui.run(method, path,
    body)` (call and wait); a failed job throws;
  - `nerdui.sleep(ms)`, `log(...)`/`console.log(...)` to the job's output and `procedure.name`.
- Calls go through an in-process router of the API built for the run, whose guard allows the
  permissions of the run's user (the caller's, with an API key's limits, or the owner's) minus
  `users:*`, `settings:write`, `environments:write` and `audit:read`; checks inside handlers
  (host:exec) use the same set. Authentication and account routes are not part of it. Remote
  environments are reached as from the UI.
- A script is interrupted at its timeout or when the job is canceled; an uncaught exception
  fails the step with its message.
- The editor is CodeMirror with JavaScript and completions of the script API.

## Consequences

- Scripts are as powerful as their user's role allows, through the same API as the UI; a
  procedure that runs by itself acts as its owner (ADR-0081).
- goja implements ECMAScript 5.1 with most of ES2015+, without Node or browser APIs (no
  `fetch`, no modules); scripts reach only nerdui's API.
- The interpreter has no memory limit; the timeout bounds a script's time.
