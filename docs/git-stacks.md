# Git stacks

A Git stack is a compose project kept in a Git repository. nerdui clones the repository, deploys
the compose file from it and updates it by pulling. See
[ADR-0039](adr/0039-git-stacks.md).

## Creating a stack

On the **Stacks** page choose **From Git** and enter:

- **Repository URL**: `https://…`, `http://…`, `ssh://…` or `git@host:owner/repo.git`. Do not put
  a password or token in the URL; save it as a credential instead.
- **Name**: the compose project name, suggested from the URL.
- **Branch or tag**: empty for the repository's default branch.
- **Compose file**: the path of the compose file or of its directory in the repository, e.g.
  `deploy` or `deploy/compose.prod.yaml`; empty for the root.
- **Credential**: needed for private repositories. HTTPS URLs use token credentials, SSH URLs
  use SSH key credentials.

The clone runs as a job in the Jobs panel, followed by `compose up` when **Deploy after cloning**
is checked. Repositories are cloned shallowly (newest commit of one branch or tag, without
submodules) into `<data-dir>/git/<name>`.

## Working with a Git stack

- The compose file is read-only in nerdui: change it in the repository.
- `.env` next to the compose file stays local. It is not in the repository (add it to
  `.gitignore`), and pulls keep it.
- **Pull and redeploy** fetches the newest commit and runs `compose up --remove-orphans` when the
  commit changed. The menu next to it has **Pull only**, a redeploy even when nothing changed,
  and one that pulls images first.
- A failed pull (unreachable server, rejected credential, missing compose file) keeps the
  previous commit and shows the error on the stack page.
- **Remove** deletes the clone and its `.env`; bring the stack down first. The repository is not
  touched.

Permissions: creating and removing need `stacks:write`; pulling, deploying and automatic
updates need `stacks:deploy`.

## Automatic updates

Under **Automatic updates** on the stack page (see [ADR-0040](adr/0040-git-stack-auto-updates.md)):

- **On a new commit**:
  - *Off*;
  - *Notify about new commits* sends a `git.update` notification, and the stack page shows the
    new commit;
  - *Pull and redeploy* pulls and runs `compose up --remove-orphans` in every namespace where
    the stack has containers. A stack that is down is only pulled. Updates run as jobs of the
    user `nerdui (Git)`, and failures are sent as `job.failed`.
- **Check the repository**: how often nerdui asks the repository for new commits, or *No
  polling* to rely on the webhook. A check transfers no files.

### Change windows

With *Pull and redeploy*, **Deploy only in a change window** limits automatic deploys to chosen
weekdays between two times, in the server's time zone, e.g. Monday to Friday from 22:00 to
06:00 (a window ending before it starts runs past midnight; equal times allow the whole day).
A commit found outside the window is recorded — the stack shows *new commit* and a
notification says it waits — and deployed once the window opens. Deploying by hand is not
limited. See [ADR-0074](adr/0074-change-windows.md).

### Webhook

**Create webhook** shows a URL with a secret token, only once. Add it to the repository as a
push webhook:

- GitHub: Settings → Webhooks → Add webhook, content type `application/json`, event *Just the
  push event*.
- GitLab: Settings → Webhooks, trigger *Push events* (and *Tag push events* for a tag).
- Gitea / Forgejo: Settings → Webhooks → Gitea, trigger *Push*.
- Anything else, e.g. a CI job: `curl -X POST <url>`.

The webhook only makes nerdui check the stack's branch or tag: pushes to other refs are ignored,
and the action is the one chosen under **On a new commit**. Calls are refused while it is *Off*.
nerdui must be reachable from the Git host. Behind a firewall, use polling. **New URL**
replaces the token, for example when it leaked; **Remove** turns the webhook off.

## Credentials

Administrators manage credentials under **Settings → Git credentials**. One credential can
serve any number of stacks; changing it takes effect on their next pull. Secrets are never shown
again after saving; leave the field empty when editing to keep them.

- **Token (HTTPS)**: an access token with read access to the repository (GitHub: a fine-grained
  token with *Contents: read*; GitLab: a deploy or project token with `read_repository`). The
  user name defaults to `git`, which GitHub and GitLab accept for tokens.
- **SSH key**: paste a private key (OpenSSH or PEM; with its passphrase if encrypted) or let
  nerdui generate an ed25519 key. Copy its public key and add it to the repository as a
  read-only deploy key.

Secrets are stored in nerdui's database in the data directory, readable only by the user running
nerdui; keep backups of the data directory as safe as the secrets.

## SSH host keys

The first key an SSH server presents is trusted and stored. If it changes later, pulls fail with
an error about a changed host key. When the change is expected (the server was reinstalled or
rotated its keys), forget the host under **Settings → Git credentials → Trusted SSH hosts**; the
next connection trusts the new key.

## Backing up stacks to Git

A *Back up stacks to Git* schedule (under Schedules) commits the configuration of the stacks of
every reachable environment to a repository of yours: `<directory>/<environment>/stacks/<stack>/`
with the compose file and a `stack.yaml` (mode, Git source, non-secret variables, names of
secret variables and of `.env` keys). Secret values are never written; restore them from an
encrypted backup of nerdui. Nothing is committed when nothing changed, and environments that
are offline keep their folders. Use a credential with write access (an access token, or an
SSH key allowed to push). See [ADR-0075](adr/0075-stacks-git-backup.md).

## Stacks as code

Under **Server settings → Stacks as code**, point nerdui to a repository in the same layout
(for example one written by a *Back up stacks to Git* schedule, then edited): each
`<directory>/<environment>/stacks/<stack>/` holds the compose file and an optional
`stack.yaml` (`mode`, `git` source, `variables`, names of `secrets`). *Compare now* lists what
applying would create, update or leave out; *Apply* applies exactly the commit you reviewed,
optionally deploying changed stacks where they run and removing stacks the repository does not
have. Secret values never come from the repository: set them on the host. With a compare
interval, nerdui notifies when the repository has new changes. See
[ADR-0076](adr/0076-stacks-as-code.md).
