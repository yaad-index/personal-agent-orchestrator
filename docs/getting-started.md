# Getting started

This page takes a new node from nothing to an agent that answers you, first from the command line and then from a chat. Each step links to the page that covers it in full. The concepts behind it are in [concepts.md](concepts.md).

## What a node needs

- **Linux**, with **tmux**: pao runs each agent in a session of its own tmux server.
- Install each agent's CLI on the node user's PATH. This walkthrough uses Claude Code with a sign-in or [login token](credentials.md). For Codex, follow the [ChatGPT subscription setup](codex.md).
- **Unprivileged user namespaces.** Every agent runs sandboxed, and the sandbox needs them. Without them pao still starts, but it starts no agent, and says why ([permissions.md](permissions.md)).
- **git**, if a profile clones its working directory from a repository.

Run pao as a user of its own. Every agent runs as that user, inside its sandbox.

## Installing

Each release carries the binary for `linux/amd64` and `linux/arm64`, named `pao_<version>_linux_<arch>`, with their checksums in `SHA256SUMS`. Download the binary and `SHA256SUMS` from the release into one directory and check it before you use it:

```sh
sha256sum -c --ignore-missing SHA256SUMS
install -m 0755 pao_<version>_linux_amd64 /usr/local/bin/pao
pao version
```

To build from source instead, you need the Go version `go.mod` names. The management UI is built into the binary, so Go is all you need. `make build` writes `bin/pao` with its version stamped in: `git describe` of the checkout, its commit and the build time. `pao version` prints them, as `pao-v0.1.0-36-g13f6717 (commit 13f67178a640, built 2026-11-29T13:52:34Z)`. A plain `go build ./cmd/pao` works too, and reports Go's own module version with the commit and that commit's time.

## Configuring a node

A node is one directory: its configuration `pao.yaml` and a `profiles` directory of profiles. pao keeps its own records in the state directory, every agent's among them.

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

`node`, `profiles_dir`, `state_dir` and `token_env` are required. Turning those three Claude Code tools off is recommended for Claude agents reached through a chat, since each waits for an answer in the agent's terminal ([agents.md](agents.md#turning-an-agents-own-tools-off)).

A profile says how to run a backend. Every agent is started from one ([agents.md](agents.md#profiles-and-agents)):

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

pao gives each agent started from it a working directory of its own and derives where Claude Code writes the agent's transcripts, in the agent's own home, so leave `workdir` and `transcript.path` out.

There is no agents directory: configuration names no agent. A `pao.yaml` that sets `agents_dir`, or an `agents/` directory beside it holding a `.yaml` file, is refused ([agents.md](agents.md#moving-from-agent-files)).

Check the whole configuration before you run it:

```sh
pao config check pao.yaml
```

It loads everything a start would, and every profile as a spawn would, and says what it would refuse. For this node it prints `ok: node "home"`, and a note that `claude-code` names no account, so no task's one-off starts from it. An agent you start yourself runs on the backend's own sign-in; add an account when you want tasks ([budget.md](budget.md)).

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

Start an agent from the profile and talk to it:

```sh
pao spawn claude-code --name notes   # belongs to the node's owner
pao agents                           # notes  -  running ...
pao message notes "hello"            # one message, without waiting for the answer
pao chat --to notes                  # a conversation on the node's local channel
```

You reach an agent you started while it exists, with no grant. Give it tags at launch with `--tag`, each a tag `pao.yaml` defines ([tags.md](tags.md)). The **Agents** page of the UI starts one the same way.

The agent keeps running, across pao restarts too, until it is stopped. `pao agent stop notes` stops it, keeping its working directory, and it starts again at its next message or with `pao agent start notes`. `pao kill notes` ends it for good and keeps what its working directory holds as a harvest. `pao attach notes --read-only` shows its terminal.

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

Last, make `notes` the channel's agent. A channel's agent is set on the running agent, never in configuration:

```sh
pao channel default chat notes
```

What alice writes to the bot now goes to `notes`, and its answers come back there. pao's own messages there start with `(pao): `, and a notice with its level in bold, such as **(pao)(warn)**. Notifications and permission asks go there by default. You can set each separately in **Access** under **Edit**. In the UI, the **Conversations** page shows each channel and the agent that answers it.

## The configuration folder

Everything the operator decides lives in one folder of text files, so it can sit in git and be handed to an agent. Runtime state (`state_dir`: messages, tokens, harvests, budget figures) is separate, and deleting it loses history, not the node.

```
pao.yaml                  node settings                                [you; pao rewrites only accounts:, tags:, gate: and secrets:]
skills/index.yaml         optional skill bundles and their paths       [you]
access.yaml               grants beyond ownership                      [pao]
people/<name>/
  index.yaml              operator flag, one handle per provider, base channel, tags, skills   [you or pao]
  channels.yaml           this person's channels                       [pao or you]
  trusted.yaml            remembered "always" answers                  [pao]
```

Nothing in the folder names an agent: standing bindings, streams and a channel's agent are set on a running agent, from chat, the CLI or the UI, and pao keeps them in its state. A `bindings:` in `pao.yaml`, or a `routes.yaml` holding bindings, streams or defaults, is refused. A file pao writes starts with a comment saying so; edit it by hand and run `pao reload`, and a file that does not load is named and the last good configuration stays. A handle (a provider and an id) belongs to one person; a folder where two people share one is refused. A node that starts with the older state files (`identity.db`, `managed.yaml`, `grants.json`, `bindings.json`, `streams.json`, `channel-defaults.json`, `policy.json`) is imported into this layout once; the originals are left untouched, so a downgrade still reads them. Pending invitations are kept in `invites.db` in the state directory.

## Next

- Start another Claude Code agent on this node, or sign it in with an account login token: [claude-code.md](claude-code.md).
- Give the agent tools: an MCP server's tools reach an agent through a tag it carries ([tags.md](tags.md)).
- Decide what it may do unasked: its permission mode and the danger groups ([permissions.md](permissions.md)).
- Write more profiles, and give pao tasks and triggers ([agents.md](agents.md#launch-profiles), [tasks.md](tasks.md)).
- Watch what each account has left ([budget.md](budget.md)).
