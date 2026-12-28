# Getting started

This page takes a new node from nothing to an agent that answers you, first from the command line and then from a chat. Each step links to the page that covers it in full. The concepts behind it are in [concepts.md](concepts.md).

## What a node needs

- **Linux**, with **tmux**: pao runs each agent in a session of its own tmux server.
- Install each agent's CLI on the node user's PATH. This walkthrough uses Claude Code with a sign-in or [login token](credentials.md). For Codex, follow the [ChatGPT subscription setup](codex.md) or the [API key setup](multi-runtime.md#use-an-api-key).
- **Unprivileged user namespaces**, for agents to run at all, but for a configured agent you set unconfined. Every agent runs sandboxed, and the sandbox needs them. Without them pao still starts, but it starts only a configured agent whose own file sets `unconfined: true` ([permissions.md](permissions.md#running-an-agent-outside-the-sandbox)).
- **git**, if a profile clones its working directory from a repository.

Run pao as a user of its own. Every agent runs as that user, so whatever that user can reach outside an agent's sandbox, an agent set unconfined can reach too.

## Installing

Each release carries the binary for `linux/amd64` and `linux/arm64`, named `pao_<version>_linux_<arch>`, with their checksums in `SHA256SUMS`. Download the binary and `SHA256SUMS` from the release into one directory and check it before you use it:

```sh
sha256sum -c --ignore-missing SHA256SUMS
install -m 0755 pao_<version>_linux_amd64 /usr/local/bin/pao
pao version
```

To build from source instead, you need the Go version `go.mod` names. The management UI is built into the binary, so Go is all you need. `make build` writes `bin/pao` with its version stamped in: `git describe` of the checkout, its commit and the build time. `pao version` prints them, as `pao-v0.1.0-36-g13f6717 (commit 13f67178a640, built 2026-11-29T13:52:34Z)`. A plain `go build ./cmd/pao` works too, and reports Go's own module version with the commit and that commit's time.

## Configuring a node

A node is one directory: its configuration `pao.yaml`, a `profiles` directory of templates and an `agents` directory of agents. pao keeps its own records in the state directory.

```yaml
# pao.yaml
node: home                 # this node's name
owner: alice               # the person the operator acts for
token_env: PAO_TOKEN       # the variable holding the operator's token
state_dir: state           # relative paths are resolved against this file
profiles_dir: profiles
# listen: 127.0.0.1:7744   # the default: the API and the UI, on localhost
profile_defaults:
  tools:
    disable: [AskUserQuestion, EnterPlanMode, ExitPlanMode]
```

`node`, `profiles_dir`, `state_dir` and `token_env` are required. `agents_dir` is `agents` beside the file unless you name another. Turning those three Claude Code tools off is recommended for Claude agents reached through a chat, since each waits for an answer in the agent's terminal ([agents.md](agents.md#turning-an-agents-own-tools-off)).

A template says how to run a backend. An agent names one template and holds what is its own ([agents.md](agents.md#templates-and-agents)):

```yaml
# profiles/claude-code.yaml
backend: claude-code
startup:
  command: claude
  ready_pattern: 'for shortcuts|bypass permissions|Try "'
  ready_timeout: 60s
transcript:
  format: claude-code
instructions: CLAUDE.md
```

```yaml
# agents/notes.yaml
name: notes
profile: claude-code
user: alice                # every agent belongs to a person
tags: [alice]              # its owner tag, the same person as user
workdir: /srv/agents/notes
```

Make the working directory before the agent starts. pao derives where Claude Code writes the agent's transcripts, in the agent's own home under the node user's `~/.pao.claude`, so leave `transcript.path` out.

Check the whole configuration before you run it:

```sh
pao config check pao.yaml
```

It loads everything a start would, and every profile as a spawn would, and says what it would refuse.

## Running it

pao reads the operator's token from the variable `token_env` names. Make one, keep it in a file only pao's user can read, and give it to pao in its environment, never on a command line:

```sh
umask 077
head -c 32 /dev/urandom | base64 > /etc/pao/token
```

For a first try, from the node's directory:

```sh
PAO_TOKEN="$(cat /etc/pao/token)" pao run pao.yaml
```

To keep it running, run it as a service. With systemd, set `KillMode=process`, so that stopping pao leaves its agents running ([running.md](running.md)). Give the token through an `EnvironmentFile` holding `PAO_TOKEN=...`.

At its first start pao adds the `owner` as a person and makes them an operator, and says so in its log.

## Reaching the agent

The command line talks to the running node, at `http://127.0.0.1:7744` unless you set `PAO_URL` or `--url`, with the token in `PAO_TOKEN` (or the variable `--token-env` names).

The operator reaches an agent only by a grant. On a new node there is none, so give yourself every agent of the owner, by its owner tag:

```sh
pao access grant operator --tag alice
```

Then start the agent and talk to it:

```sh
pao agent start notes
pao agents --all                 # notes  -  running ...
pao message notes "hello"        # one message, without waiting for the answer
pao chat --to notes              # a conversation on the node's local channel
```

A configured agent doesn't start when pao does: it starts at its first message, or with `pao agent start`. It then keeps running, across pao restarts too, until it is stopped. `pao attach notes --read-only` shows its terminal.

The management UI is at `http://127.0.0.1:7744/ui/`. Sign in with the operator's token. It acts as the operator, so keep it on localhost and reach it from elsewhere over an SSH tunnel ([ui.md](ui.md)).

## Reaching it from chat

A chat platform is reached through a *provider*, the bot's connection, and each conversation on it is a *channel* that belongs to one person and is answered by one agent ([channels.md](channels.md)). Make a bot on the platform, then add the provider and the owner's private channel to `pao.yaml`:

```yaml
providers:
  - name: bot
    kind: bot
    credential_env: PAO_BOT_TOKEN          # the bot's token, in pao's environment
    options:
      endpoint: "https://<bot API host>/bot{token}/{method}"
channels:
  - id: 1
    name: chat
    provider: bot
    owner: alice
    target: private                        # alice's private conversation with the bot
```

Give pao `PAO_BOT_TOKEN` as you gave it `PAO_TOKEN`, check the configuration, and restart pao. The channels in `pao.yaml` are read when it starts.

pao acts only on a message from the channel's owner, so tell it which chat account is alice's. Make an invitation:

```sh
pao identity invite alice
```

It prints a secret once. Within its time, alice sends the bot privately `/register <secret>`. That binds her chat account to her, on that provider. An operator who knows the account's sender id can bind it directly with `pao identity bind bot <sender id> alice` instead.

Last, make `notes` the channel's agent:

```sh
pao channel default chat notes
```

What alice writes to the bot now goes to `notes`, and its answers come back there. pao's own messages there start with `[pao]: `. Notifications and permission asks go there by default. You can set each separately in **Access** under **Edit**. In the UI, the **Conversations** page shows each channel and the agent that answers it.

## The configuration folder

Everything the operator decides lives in one folder of text files, so it can sit in git and be handed to an agent. Runtime state (`state_dir`: messages, tokens, harvests, budget figures) is separate, and deleting it loses history, not the node.

```
pao.yaml                  node settings                                [you; pao rewrites only accounts:, tags:, gate: and secrets:]
access.yaml               grants beyond ownership                      [pao]
people/<name>/
  index.yaml              operator flag, one handle per provider, base channel, tags, skills   [you or pao]
  channels.yaml           this person's channels                       [pao or you]
  routes.yaml             streams, standing bindings, default agents   [pao]
  trusted.yaml            remembered "always" answers                  [pao]
```

A file pao writes starts with a comment saying so; edit it by hand and run `pao reload`, and a file that does not load is named and the last good configuration stays. A handle (a provider and an id) belongs to one person; a folder where two people share one is refused. A node that starts with the older state files (`identity.db`, `managed.yaml`, `grants.json`, `bindings.json`, `streams.json`, `channel-defaults.json`, `policy.json`) is imported into this layout once; the originals are left untouched, so a downgrade still reads them. Pending invitations are kept in `invites.db` in the state directory.

## Next

- Add another Claude Code agent to this node, or sign it in with an account login token: [claude-code.md](claude-code.md).
- Give the agent tools: an MCP server's tools reach an agent through a tag it carries ([tags.md](tags.md)).
- Decide what it may do unasked: its permission mode and the danger groups ([permissions.md](permissions.md)).
- Start temporary agents from profiles, and give pao tasks and triggers ([agents.md](agents.md#launch-profiles), [tasks.md](tasks.md)).
- Watch what each account has left ([budget.md](budget.md)).
