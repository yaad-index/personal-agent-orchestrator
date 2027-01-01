# Set up a Claude Code agent on an existing node

Start an agent called `helper` on a Linux pao node that is already
running. You can chat with it, attach to its terminal and, once its
profile names an account, schedule work for it.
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

pao makes each agent's working directory itself, under its state
directory, when the agent first starts. The agent owns every file in it
([permissions.md](permissions.md#an-agents-own-working-directory)). Find
the path on the **Agents** card under **Working directory** or with
`pao agent workdir helper`. To work on an existing project, mount it into
the agent's home with a tag ([permissions.md](permissions.md#a-tags-folders)).
Review the project first: Claude Code reads instructions and settings
from it, and pao answers its "trust this folder" question for it at each
start.

The examples use the Linux home `/home/pao` and pao owner `alice`.
Substitute your own values.

## 2. Choose how it signs in

Every Claude Code agent keeps its history, settings and caches in a home
of its own, under the service user's `~/.pao.claude`, so no agent sees the
service user's own `~/.claude` or a sign-in kept there. The home is the
agent's by its name and working directory, and pao works out where its
transcripts are, so leave `transcript.path` out of the profile. pao gives each agent
its sign-in from an account, configured once. Choose **one** of these.

- **An account login token.** Run `claude setup-token` once and put the
  token it prints in a secret file readable only by the service user (0600).
  Name it on a `claude-subscription` account, with `deliver: direct` or
  `deliver: proxy`, and name that account on the profile.
  [A subscription's login token](budget.md#a-subscriptions-login-token)
  covers every field, its expiry and renewal. An agent on such an account
  does not start while the service user's home holds a CLI login or a
  saved API key, so remove those once the token is in place.
- **An API key.** Give it as a secret put into calls to `api.anthropic.com`
  in `ANTHROPIC_API_KEY`, carried by a tag the agent is started with, as
  [secrets](tasks.md#secrets) describes.

Never paste a token or the login file into a chat, and never copy it into
an agent's working directory.

## 3. Add the profile

If the node already has a Claude Code profile, such as the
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
  command such as `claude --model sonnet`, in a profile of its own.
  pao sets its own options for the MCP configuration, the settings
  sources and the gate hook, and refuses a command that sets them.
- With no `inherit`, the agent loads none of the service user's own
  instructions, MCP servers, skills, settings or memory,   only the
  profile's and pao's. List the ones it should load, for example
  `inherit: [instructions]`. What it inherits is shown, read-only, in the
  agent's own home: `settings.json` and `plugins` for `settings`, `skills`
  and `commands` for `skills`, `CLAUDE.md` for `instructions`. The user's
  own skills load only with `settings` inherited too.
  A profile can't inherit `mcp`: Claude Code keeps the user's own MCP
  servers among the rest of its state, which an agent's own home doesn't
  share, so name them in pao's config instead.
- `instructions` names the file in the working directory where pao
  lists the skills and mounted folders the agent's tags give it. Put the
  agent's role there too.
- `prompts` answers Claude Code's first-run theme picker with its
  highlighted choice. pao answers the "trust this folder" question by
  itself. `blocking` lets pao forward any other menu the agent stops at
  to you ([agents.md](agents.md#profiles-and-agents)).
- The node's `profile_defaults.tools.disable` applies unless the profile
  sets its own list. The starter list turns off `AskUserQuestion`,
  `EnterPlanMode` and `ExitPlanMode`, which wait in the terminal for an
  answer a chat cannot give ([agents.md](agents.md#turning-an-agents-own-tools-off)).

Run `pao config check pao.yaml`. A profile carries no name, user, tags
or working directory of any one agent: those are given when an agent is
started from it.

## 4. Start the agent

For chat alone, leave `account` unset. To schedule tasks, the profile
needs an account with headroom: an agent whose profile names none never
has any, and `pao config check` notes such a profile. For the CLI login,
add an account such as

```yaml
# additions to pao.yaml
accounts:
  - name: sub
    metered: true
    reader: claude-subscription
```

and add `account: sub` to the profile. The agents on the account report
its usage ([budget.md](budget.md)). A change to `accounts:` takes a restart
of the [pao service](running.md); running agents keep running across it.

Start the agent from the profile, from the CLI or from **Start an agent**
on the **Agents** page:

```sh
pao spawn claude-code --name helper --mode ask
pao agents
```

Give its tags at launch with `--tag`, once per tag; each must be a tag in
the node's `tags:`. The agent belongs to the node's owner unless you name
another person with `--user`. The operator reaches an agent it started
without a grant.

## 5. Check it works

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

## Where an agent's settings come from

| Setting | Where it comes from |
|---|---|
| How to run Claude Code (command, ready pattern, `inherit`, tools) | The profile it was started from |
| Name | The name given at launch, or one made from the profile's |
| Working directory | Made by pao; filled from the profile's `workdir:` source, if it has one |
| Transcript path | Worked out from the working directory |
| Account, budget, compaction policy | The profile |
| Tags | Given at launch; changed later with `pao agent tags` |
| `user` | The node's owner or the person the operator selects for an operator launch, the parent agent's user for an agent launch, or the caller for an internal request from a person |
| Mode | `pao spawn --mode`, or `pao agent mode` later |
| Sign-in | The node's Claude Code login, or the account's token |

A profile cannot set a mode. pao keeps the agent's record, its tags and
mode included, across its own restarts. `pao agent stop helper` stops it
and keeps its working directory; `pao kill helper` ends it and harvests
its working directory. A task's one-off is an agent pao starts to work
one task, and has end only. [Agents](agents.md#profiles) covers
profiles.

## If startup or delivery fails

| Symptom | Check |
|---|---|
| The start times out on a sign-in screen | Sign in as in step 2, as the service user, then start the agent again. Another first-run menu can be answered by a profile `prompts` entry ([agents.md](agents.md#profiles-and-agents)). |
| The start refuses with a login error | With an account login token, remove the file or setting the error names from the service user's home. |
| `claude` is not found | Install it on the service's `PATH`, then restart the service. |
| The agent waits on a question in its terminal | Check that `profile_defaults` or the profile turns off `AskUserQuestion`, `EnterPlanMode` and `ExitPlanMode`. |
| No reply reaches the chat | Remove `transcript.path` from the profile, so pao derives it in the agent's own home. |
| The agent shows **stale link** after a pao restart | It has lost pao's tools until it restarts. Run `pao agent restart helper`, which starts a new conversation ([running.md](running.md#what-a-restart-keeps-and-what-it-doesnt)). |
| Auto mode still asks | The agent was not started sandboxed. Stop and start it ([permissions.md](permissions.md)). |
