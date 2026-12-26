# Set up a Claude Code agent on an existing node

Add a configured agent called `helper` to a Linux pao node that is
already running. It works in one project directory. You can chat with it,
attach to its terminal and, once it has an account, schedule work for it.
[Getting started](getting-started.md) builds a new node with Claude Code.
This page is for adding a Claude Code agent to a node you already run.
For Codex, see [Set up a Codex agent](codex.md).

## 1. Check the node and the CLI

Run these checks as the Linux user that runs pao, with the service's
`HOME` and `PATH`. Run the remaining commands from the node directory
containing `pao.yaml`. The operator CLI also needs the node's
[operator token](getting-started.md#running-it).

```sh
pao version
tmux -V
claude --version
pao config check pao.yaml
```

Install any missing [node prerequisites](getting-started.md#what-a-node-needs).
Install [Claude Code](https://code.claude.com/docs) for the service user,
so that `claude` is on the service's `PATH`, not only your own shell's.

To let pao assign the [agent home](agents.md), skip the directory setup
below. In step 4, leave the working directory blank in the UI or omit
both `workdir` and `transcript` in YAML. Find the path on the **Agents**
card under **Working directory** or run `pao agent workdir helper`.
Pao creates the directory on first launch.

The examples use the Linux home `/home/pao`, pao owner `alice` and
project `/srv/agents/helper`. Substitute your own values. Give the agent
a directory of its own: it owns every file in it
([permissions.md](permissions.md#an-agents-own-working-directory)).

```sh
mkdir -p /srv/agents/helper
realpath /srv/agents/helper
```

Use the exact absolute path `realpath` returns. Keep it outside pao's
state directory and the node's configuration directory. Review the
project and its parent directories first: Claude Code reads instructions
and settings from them, and pao answers its "trust this folder" question
for it at each start.

## 2. Choose how it signs in

Every Claude Code agent keeps its history, settings and caches in a home
of its own, under the service user's `~/.pao.claude`, so no agent sees the
service user's own `~/.claude` or a sign-in kept there. The home is the
agent's by its name and working directory, so two agents in one working
directory share nothing. An agent needs a `workdir` for pao to find its
transcripts there: leave out both `workdir` and `transcript.path` for one pao
assigns. `pao config check` notes an agent with a `transcript.path` and no
`workdir`, which does not start. pao gives each agent
its sign-in from an account, configured once. Choose **one** of these.

- **An account login token.** Run `claude setup-token` once and put the
  token it prints in a secret file readable only by the service user (0600).
  Name it on a `claude-subscription` account, with `deliver: direct` or
  `deliver: proxy`, and name that account on the template or the agent.
  [A subscription's login token](budget.md#a-subscriptions-login-token)
  covers every field, its expiry and renewal. An agent on such an account
  does not start while the service user's home holds a CLI login or a
  saved API key, so remove those once the token is in place.
- **An API key.** Give it as a secret put into calls to `api.anthropic.com`
  in `ANTHROPIC_API_KEY`, carried by the agents' tag, as
  [secrets](tasks.md#secrets) describes.

Never paste a token or the login file into a chat, and never copy it into
an agent's working directory.

## 3. Add the template

If the node already has a Claude Code template, such as the
`profiles/claude-code.yaml` from [Getting started](getting-started.md#configuring-a-node),
reuse it and go to step 4. Otherwise save this in the node's profiles
directory:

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
blocking: '(?m)^\s*❯ '
prompts:
  - about: choose the theme
    match: Choose the text style that looks best with your terminal
    keys: [Enter]
    tries: 2
```

- `startup.command` runs the CLI's default model. To choose one, use a
  command such as `claude --model sonnet`, in a template of its own.
  pao sets its own options for the MCP configuration, the settings
  sources and the gate hook, and refuses a command that sets them.
- With no `inherit`, the agent loads none of the service user's own
  instructions, MCP servers, skills, settings or memory, only the
  template's and pao's. List the ones it should load, for example
  `inherit: [instructions]`. What it inherits is shown, read-only, in the
  agent's own home: `settings.json` and `plugins` for `settings`, `skills`
  and `commands` for `skills`, `CLAUDE.md` for `instructions`. The user's
  own skills load only with `settings` inherited too, and `pao config
  check` refuses `settings` without `skills` for an agent set unconfined.
  A template can't inherit `mcp`: Claude Code keeps the user's own MCP
  servers among the rest of its state, which an agent's own home doesn't
  share, so name them in pao's config instead.
- `instructions` names the file in the working directory where pao
  lists the skills and mounted folders the agent's tags give it. Put the
  agent's role there too.
- `prompts` answers Claude Code's first-run theme picker with its
  highlighted choice. pao answers the "trust this folder" question by
  itself. `blocking` lets pao forward any other menu the agent stops at
  to you ([agents.md](agents.md#templates-and-agents)).
- The node's `profile_defaults.tools.disable` applies unless the template
  sets its own list. The starter list turns off `AskUserQuestion`,
  `EnterPlanMode` and `ExitPlanMode`, which wait in the terminal for an
  answer a chat cannot give ([agents.md](agents.md#turning-an-agents-own-tools-off)).

pao reads templates when it starts. Run `pao config check pao.yaml`, then
restart the [pao service](running.md). Running agents keep running across
the restart.

## 4. Create the agent

For chat alone, leave `account` unset. To schedule tasks for the agent,
it needs an account with headroom: an agent that names none never has
any. For the CLI login, add an account such as

```yaml
# additions to pao.yaml
accounts:
  - name: sub
    metered: true
    reader: claude-subscription
```

and add `account: sub` to the template or the agent. The agents on the
account report its usage ([budget.md](budget.md)).

Choose **one** of these paths.

- **UI.** Open **New agent** on the **Profiles** page, choose the
  template, and enter `helper`, the absolute workdir and the tags. The UI
  fills in the transcript path and makes the agent belong to the node's
  owner. Read the file it shows, then create it. A new agent is added
  without a restart.
- **Files.** Save the agent below as `agents/helper.yaml`, run
  `pao config check pao.yaml` and restart the service.

```yaml
# agents/helper.yaml
name: helper
profile: claude-code
user: alice
tags: [alice]
workdir: /srv/agents/helper
mode: ask
```

Leave `transcript.path` out: pao derives it, as Claude Code writes an
agent's transcripts in the agent's own home. A path under the service
user's `~/.claude/projects/` is refused, as no agent writes there.

The operator reaches an agent only through a grant. If no grant of yours
covers `helper`, by its name or one of its tags, grant it on the running node:

```sh
pao access grant operator --agent helper
```

`--tag alice` grants every agent of Alice's instead.

## 5. Start it and check it works

```sh
pao agent start helper
pao agents --all
```

A first start can take longer while Claude Code sets itself up. If the
start times out, attach and look at the screen.

```sh
pao attach helper
```

Detach with **Ctrl-b** then **d**. The agent keeps running. Typing into
the pane acts as the agent's terminal user, so use
`pao attach helper --read-only` just to watch.

Chat with it:

```sh
pao chat --to helper
```

Ask for a short reply first. Then try a bounded edit and a check in the
workdir, where `pao-check.txt` does not already exist:

> Create pao-check.txt containing only the word ready. Run
> `cat pao-check.txt` and report what it printed. Leave all other files alone.

In ask mode a write with Claude Code's own file tools runs unasked, since
it is in the agent's own workdir. The `cat` is a shell command, so it is
put to you, as a write through the shell would be. Answer it on
the **Approvals** page, or with `/pao allow <question>` on your chat
channel if you have one. Check the file yourself, then remove it.

## 6. Permission modes and approvals

Every tool call goes through pao's gate, which Claude Code runs as a
hook pao gives it, whatever the settings the agent loads.

- **ask**, the default, puts to you every action that no rule, remembered
  answer or own-file access already allows.
- **auto** runs green actions unasked. **skip** also runs yellow ones.
  Red actions are always put to you.
- **plan** runs only reads.

[Permissions](permissions.md#an-agents-permission-mode) covers
levels, groups and rules. The mode decides what the agent is asked,
never what it sees: every agent runs sandboxed where the node can
sandbox. Auto and skip take effect only in a session that started
sandboxed. Set the mode while the
agent is stopped so it takes effect at its next start:

```sh
pao agent stop helper
pao agent mode helper auto
pao agent start helper
pao agent mode helper
```

The last command shows the mode in effect. If it says the agent was not
started confined, it still asks. A tag with a stricter mode wins over the
agent's own. Stopping the agent ends its conversation.

A sandboxed agent sees its workdir, its inbox and its own Claude Code home,
and none of the rest of the service user's home. It
reaches the network only through its own proxy.

## Configured and temporary agents

`helper` is a **configured** agent: a file you write, started and
stopped by you, and kept across pao restarts. A **temporary** agent is
spawned from a **profile** and ends with its kill, which harvests its
workdir. A task's one-off is a temporary agent pao spawns to work one
task.

| Setting | Configured agent | Temporary agent |
|---|---|---|
| How to run Claude Code (command, ready pattern, `inherit`, tools) | The template the agent names | The selected profile |
| Name, workdir | The agent file | The name given at spawn, or one made from the profile's; the workdir comes from the profile's `workdir:` |
| Transcript path | The agent file, or the UI fills it in | Worked out from the workdir |
| Tags, account, budget, compaction policy | The agent file; the account may come from the template | The profile sets account, budget and compaction. The launcher supplies all tags |
| `user` | The agent file | The node's owner, or a person the operator names, when the operator launches it; the launching agent's user otherwise |
| Mode | `mode:` in the agent file, or `pao agent mode` | `pao spawn --mode`, or `pao agent mode` while it runs |
| Sign-in | The node's Claude Code login, or the account's token | The same |

A profile cannot set a mode. [Agents](agents.md#launch-profiles)
covers profiles. `pao spawn <profile>` starts one, and `pao kill <name>`
ends it and harvests its workdir.

## If startup or delivery fails

| Symptom | Check |
|---|---|
| The start times out on a sign-in screen | Sign in as in step 2, as the service user, then start the agent again. Another first-run menu can be answered by a template `prompts` entry ([agents.md](agents.md#templates-and-agents)). |
| The start refuses with a login error | With an account login token, remove the file or setting the error names from the service user's home. |
| `claude` is not found | Install it on the service's `PATH`, then restart the service. |
| The agent waits on a question in its terminal | Check that `profile_defaults` or the template turns off `AskUserQuestion`, `EnterPlanMode` and `ExitPlanMode`. |
| No reply reaches the chat | Remove `transcript.path` from the agent's file, so pao derives it in the agent's own home. |
| The agent shows **stale link** after a pao restart | It has lost pao's tools until it restarts. Run `pao agent restart helper`, which starts a new conversation ([running.md](running.md#what-a-restart-keeps-and-what-it-doesnt)). |
| Auto mode still asks | The agent was not started sandboxed, or it is set unconfined. Stop and start it ([permissions.md](permissions.md#running-an-agent-outside-the-sandbox)). |
