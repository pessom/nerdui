# 0074. Change windows of Git stacks

- **Status:** Accepted
- **Date:** 2026-12-13

## Context

Git stacks can be pulled and redeployed automatically when polling or a webhook finds a new
commit (ADR-0040). #92 asks to allow this only in time windows (days and hours per stack), as
GitOps change windows do: changes outside a window wait for it.

## Options considered

- **Windows as schedules** (a `stack.redeploy` schedule at the window's start): already
  possible, but a schedule redeploys whether or not anything changed, and a commit found
  during the window waits for the next start.
- **A window on the Git stack** (chosen): the automatic deploy checks it; commits found
  outside are kept as pending and deployed when the window opens.
- **Several windows per stack, or shared named windows**: more flexible, but one weekly window
  covers the common case (nights, weekends); shared windows can come later.

## Decision

- A Git stack in *deploy* mode may have one window: weekdays and a start and end time
  (minutes), in the server's time zone like schedules (ADR-0048). An end before the start runs
  past midnight, so the morning after an allowed evening belongs to it; equal times allow the
  whole day. Stored on the stack (migration 30), set with the automatic update settings
  (`window` of `PUT .../git/auto`; absent clears it).
- A commit found outside the window is recorded as the remote commit (shown as *new commit*)
  and announced once ("waits for its change window"). Polling deploys a pending commit as soon
  as the window is open, without waiting for the polling interval, and tries again at most
  every 5 minutes while it stays pending.
- Pulling and deploying by hand, and the *notify* mode, are not limited.

## Consequences

- An urgent fix outside the window is deployed by hand.
- A window applies per stack and host: for a group deploy (ADR-0070) windows are not checked.
