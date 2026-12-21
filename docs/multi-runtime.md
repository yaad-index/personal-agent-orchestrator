# Claude Code and Codex on one node

Start with the three files in [Getting started](getting-started.md)
for the node, the Claude Code template and the `notes` agent. The examples
assume Linux, tmux, a node user with home `/home/pao` and an operator named
`alice`. Run the CLI checks and create the directories as the node user.

```sh
claude --version
codex --version
mkdir -p /srv/agents/notes /srv/agents/research
pao config check pao.yaml
```

The check should report one agent. Sign in to Claude Code as the node user
or configure [account login](credentials.md). The starter command uses the
CLI default model. To choose one, set `startup.command` in the Claude
template to a command such as `claude --model sonnet`.

## Add research

Copy the [Codex template](agents.md#running-a-configured-codex-agent) to
`profiles/codex.yaml`. Choose a model your API key can use. The adapter
accepts `codex` alone or with a single `--model MODEL` or `-m MODEL` option.
Review the workdir and its parents before launch. The adapter marks the
project trusted.

### Choose how to supply the API key

For a shared node use proxy injection. Add this top-level entry to `pao.yaml`, merging into any existing
`secrets` list. Give the daemon the API key as `PAO_RESEARCH_KEY` through
its protected service environment. Keep the value out of YAML and argv.

```yaml
# additions to pao.yaml
secrets:
  - name: research-key
    env: PAO_RESEARCH_KEY
    inject:
      hosts: [api.openai.com]
      env: OPENAI_API_KEY
    tags: [research]
```

The [proxy](tasks.md) substitutes the key for a placeholder on requests
to that host from agents carrying the `research` tag. Check who can grant
that tag. Unconfined agents run as the same OS user and can reach that
user's files. Use separate OS identities for mutually untrusted workloads.

On a dedicated node where every agent may hold the key, you can instead
supply `OPENAI_API_KEY` in the protected service environment and omit the
injection entry and `PAO_RESEARCH_KEY`. The CLI reads the actual key from
its environment. Other sessions can inherit it too. This choice changes
credential delivery only. The node's egress policy still applies. An
existing tmux server can retain its original environment across a daemon
restart, so plan for that when rotating a directly inherited key.

### Create the agent

Create `agents/research.yaml` beside `agents/notes.yaml`. The path below
assumes the exact home and workdir shown. For different paths use
**New agent** in the UI to compute the transcript directory or follow
the [path instructions](agents.md#running-a-configured-codex-agent).

```yaml
# agents/research.yaml
name: research
profile: codex
user: alice
tags: [alice, research]
workdir: /srv/agents/research
transcript:
  path: /home/pao/.pao.codex/eb88d920400dc361a29f871720f4e5c207c678152eed0612d2fb0f16c298c2b1
```

## Verify both agents

Run `pao config check pao.yaml` again as the node user. Expect two agents.
This checks the schema and backend requirements. It cannot verify a model
entitlement or sign-in. Start or restart [the service](running.md) with
`PAO_TOKEN` and the provider variable chosen above. Give the
operator CLI `PAO_TOKEN`. On a fresh node grant access to Alice's agents.

```sh
pao access grant operator --tag alice
pao agent start notes
pao agent start research
```

During the first Codex start, run `pao attach research` in another terminal.
Review the generated pao hook before accepting it. Detach with Ctrl-b then
d. Check `pao agents --all` for two running agents. Open each chat in its
own terminal.

```sh
pao chat --to notes
pao chat --to research
```

Ask notes to reply with `notes-one` and research with `research-two`.
Check each reply arrives in the intended chat exactly once. Restart the
daemon with tmux sessions preserved and try fresh phrases. The sessions
should continue without replaying the old replies.

## Compatibility and troubleshooting

| Area | Claude Code | Codex |
|---|---|---|
| Credentials | CLI sign-in or supported account login | Responses API key. The private home does not use a personal CLI sign-in. |
| Workspaces | Configured agents and provisioned recipes | Configured agents only, one trusted workdir per name |
| Inheritance | The starter template requests isolation across all five categories | Inherits instructions, MCP, skills and settings. Native memories are off and memory mounts are unsupported. |
| Tools | Supports named exclusions, including the starter defaults | Requires an empty exclusion list. Generated settings disable shell tools and web search and request a read-only sandbox. |
| Output | Project JSONL transcripts | One active rollout in the private home. Relaunch archives prior sessions without pruning. |

Both use tmux and pao's gate. [Permission modes](permissions.md) govern
pao decisions. Codex also uses native on-request approval. Auto and skip
cannot accept a new or changed hook. Check tool enforcement with the
installed version before granting unattended access.

- **Upgrading Claude**. Keep the existing split template and agent files.
  Run the config check before and after the upgrade. If it reports the
  old combined format, run `pao config migrate pao.yaml` and check again.
  Legacy hook commands missing a backend name now fail closed. Restart
  those agents to regenerate the hook. Named Claude hooks need no rewrite.
- **Tool exclusion error**. Check node defaults. The Codex template's
  explicit empty list replaces them for Codex alone. If those exclusions
  are mandatory, use an adapter that can enforce them.
- **Startup timeout**. Inspect the pane with `pao attach research`. Check
  hook review, provider key, tag and model. A session whose trust cannot
  be verified is left running without adoption. Inspect it before
  restarting with `pao agent restart research`, which starts a new session.
- **Missing output**. Check the node log, ownership and transcript path.
  Keep Codex directories private (0700). Multiple active rollouts pause
  mirroring. Preserve the files and establish which session owns them
  before moving any aside. Avoid sharing workdirs between agents.
