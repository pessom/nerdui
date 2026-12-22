# Command-line client: nerduictl

`nerduictl` manages containers, stacks, images and jobs of a nerdui server from a terminal or a
CI pipeline through the API (ADR-0080). It runs on Linux, macOS and Windows and needs no
container runtime.

## Install

Download `nerduictl_<version>_<os>_<arch>` from the
[releases](https://github.com/pessom/nerdui/releases), check it against `checksums.txt` and
put `nerduictl` on your `PATH`:

```sh
tar -xzf nerduictl_*_darwin_arm64.tar.gz nerduictl
sudo install nerduictl /usr/local/bin/
```

From a checkout: `make build-cli` (`GOOS=windows make build-cli` for another platform).

## Sign in

```sh
nerduictl login https://nerdui.example.com
```

nerduictl shows a code and opens nerdui in your browser (`--no-browser` only prints the
address). Check that the page shows the same code, choose the access of the client's API key
and approve. The key is named `nerduictl on <host>`; revoke it under **API keys** when you no
longer need it.

With an API key you already have:

```sh
echo "$NERDUI_KEY" | nerduictl login https://nerdui.example.com --token -
```

A server with a self-signed certificate needs `--insecure` or `--ca-cert ca.pem`. Each sign-in
is saved as a context named after the host (`--name` to choose); `nerduictl context ls` and
`nerduictl context use <name>` switch servers. The contexts and their keys are kept in
`nerduictl/config.json` in your config directory (`~/.config` on Linux, `~/Library/Application
Support` on macOS, `%AppData%` on Windows), readable by you only; `NERDUICTL_CONFIG` names
another file.

## Use

Commands work on the environment `local` unless the context has another default
(`nerduictl context set-env edge`) or `-e/--env` names one. `-n/--namespace` picks a containerd
namespace and `-o json` prints JSON.

```sh
nerduictl env ls
nerduictl ps -a
nerduictl logs -f web            # name, ID or unique ID prefix
nerduictl exec web -- sh
nerduictl container restart web

nerduictl stack ls
nerduictl stack deploy web -f compose.yaml --pull   # create or update, then compose up
nerduictl stack down web
nerduictl image pull nginx:1.27
nerduictl job ls
nerduictl procedure run release  # run a procedure as you and show its stages
nerduictl api GET /environments  # any endpoint of the API documentation
```

Stack operations and pulls run as jobs on the server: nerduictl shows their output and exits
with code 1 when the job fails; `-d/--detach` prints the job's ID instead (`nerduictl job
watch <id>` follows it). `exec` exits with the command's exit code.

## In CI

Create an API key with only the permissions the pipeline needs (for `stack deploy`:
`stacks:read`, `stacks:write`, `stacks:deploy` and `jobs:read`), store it as a secret and set
it with the server's address:

```yaml
- run: nerduictl -e production stack deploy web -f compose.yaml --pull
  env:
    NERDUI_SERVER: https://nerdui.example.com
    NERDUI_TOKEN: ${{ secrets.NERDUI_TOKEN }}
```
