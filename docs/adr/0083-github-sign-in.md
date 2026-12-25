# 0083. Sign-in with GitHub

- **Status:** Accepted
- **Date:** 2026-12-26

## Context

Single sign-on (ADR-0056) speaks OpenID Connect, with presets for popular providers (#99).
GitHub, which many self-hosters use as their identity, signs users in with plain OAuth 2.0:
no discovery document, no ID token, no groups claim. Until now it needed an OpenID Connect
bridge such as dex.

## Options considered

- **A bridge only** (dex, Authentik): one more service to run.
- **Several providers at once**: a list of providers, each with its button; needs a migration of
  the settings and more UI. Not needed now (chosen by the user: one provider).
- **GitHub as a second kind of the one provider** (chosen): `provider: github` in the same
  settings, OAuth 2.0 with PKCE, then GitHub's API.

## Decision

- The single sign-on settings get `provider`: `oidc` (default) or `github`. For GitHub,
  `issuer` is the GitHub Enterprise Server URL (empty: github.com, API `api.github.com`;
  otherwise `<url>/api/v3`); the claims settings do not apply.
- A sign-in exchanges the code (with PKCE) and reads `GET /user` (numeric ID and login) and,
  for the group, `GET /user/orgs` and, for a team, `GET /user/teams` (up to 500 each). The link
  is `<GitHub URL> <user ID>`; the username is the login. Default scopes `read:user read:org`.
- `group` is required for GitHub: an organization (`acme`) or a team (`acme/ops`), compared
  without case. GitHub users can rename themselves and freed logins can be registered by anyone,
  so linking by login without membership would let a stranger take over an unlinked account
  with the same name; membership is decided by the organization's owners.
- Saving GitHub settings does not contact GitHub.

## Consequences

- Organizations that restrict OAuth App access must approve the app, or memberships stay hidden
  and members are refused.
- A renamed GitHub user keeps their nerdui account (the link is the ID); the nerdui username
  stays the old login until changed.
