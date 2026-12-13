# 0073. Server identity and key rotation for agents

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

Agents pin the SHA-256 fingerprint of the server's certificate from the enrolment command
(ADR-0062). nerdui's self-signed certificate lasts 825 days and is renewed with a new key 30
days before it expires (ADR-0005); switching to a certificate of one's own or Let's Encrypt
changes it too. Every pinned agent then refuses the server until it is enrolled again. #101
also asks for mutual authentication between server and agents with key rotation, and for
custom certificates (already there: `--tls-cert`/`--tls-key`, reloaded on change, and ACME).

The agent already authenticates with an Ed25519 key and a signed challenge; the server with
its pinned certificate.

## Options considered

- **mTLS with a CA of the server** issuing short-lived client certificates to agents: a second
  authentication besides the agent key, its own renewal, and a migration of enrolled agents.
- **Pin the certificate's public key** and keep the key when renewing: fixes renewals, not a
  change of certificate.
- **A server identity key bound to the TLS session** (chosen): the server signs the keying
  material of each TLS session (RFC 5705) with a long-lived Ed25519 key; the agent checks that
  signature instead of the certificate. A man in the middle has two different sessions and
  cannot produce the signature, so the certificate can change freely.

## Decision

- The server's identity key is derived from its secret key (HKDF, `secret.key`, which backups
  include), so restoring a backup keeps it.
- On a tunnel, the server's challenge carries its identity key and a signature over the
  environment, the nonce and the session's exported keying material. The enrolment answer
  carries the key too.
- An agent enrolled with a fingerprint stores the server's key from the enrolment answer, or —
  enrolled before this — from its first connection over the pinned certificate. From then on
  it skips certificate checks and refuses a server whose signature is missing or wrong, before
  answering the challenge. Agents enrolled without a fingerprint keep checking the certificate
  with the system's CAs.
- The agent's own signature also covers the session's keying material (`bound`), so a relayed
  answer is useless; the server still accepts unbound answers from older agents.
- **Agent key rotation:** the server asks the connected agent to prepare a new key (kept next
  to the current one), stores the new public key and then tells the agent to switch. If the
  last step fails, the agent, refused with its old key, switches to the prepared one and
  connects. Keys are rotated when an agent connects and its key is older than 90 days, and on
  demand (`POST /api/v1/environments/{env}/agent-key`, `environments:write`, a button on the
  Environments page). Migration 29 records when each key was set.

## Consequences

- Changing or renewing the server's certificate no longer disconnects agents that connected
  once since upgrading. Agents still on an older version, or not connected since, need the old
  certificate until they do, or a new enrolment.
- A TLS-terminating proxy between agent and server breaks the binding: such setups enrol
  agents without a fingerprint (CA-checked certificates), as before.
- Losing `secret.key` changes the server's identity: agents must be enrolled again (stored
  secrets are lost anyway).
