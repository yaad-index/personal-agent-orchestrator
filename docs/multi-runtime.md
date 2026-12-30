# Claude Code and Codex on one node

## Compare workflows

Both backends run agents started from a profile, with a working
directory kept across pao restarts, chat, scheduled tasks and an
attachable tmux pane. Adding the Codex profile below leaves existing
Claude Code logins, profiles and gate rules in place.

<!-- BEGIN generated harness comparison -->

| Workflow | [Claude Code](claude-code.md) | [Codex with ChatGPT](codex.md) |
|---|---|---|
| Sign in | Agents can share the service user's CLI login or use [account login tokens](claude-code.md#2-choose-how-it-signs-in). | Every agent [shares the service user's ChatGPT login](codex.md#4-sign-in-and-start-the-agent) through an account with `login_owner` and `share_login: true`. |
| Use an existing project | [Mount a project by tag](permissions.md#a-tags-folders) into the agent's home. | Use the [same mount setup](codex.md#7-mount-an-existing-project). Keep private Codex state outside the project. Each agent needs a separate workdir. |
| Run unattended | Pao supplies the gate hook. Its rules and the agent's mode govern each call. | Agents use only the managed pao gate. |
| Edit and test | Authorize the file tools and shell commands the job needs. | Enable [patches](#allow-patches) and [commands](#run-shell-commands). Authorize `apply_patch` and `Bash` separately. Confined commands use the agent's egress proxy. |
| Schedule an existing agent | Use an account with enough budget headroom. | [Name a metered account](#schedule-work-for-research) on the profile. Match the budget reader to the account's limit windows. |
| Start from a profile | [Profiles](agents.md#launch-profiles) support manual launches and scheduled one-offs, including checkout attachments and harvests. | [Read-only reviewers](codex.md#read-only-reviewers) and one-offs need an operator launch or an operator-owned task. Agent-initiated spawns and harvest seeds are refused. |
| Grant tools and skills | Tags grant tools and list skills in the agent's instructions. | Tags also apply. Allow [skill file reads](#read-tag-skills) for the skills listed in `AGENTS.md`. |
| Carry memory between tasks | A [memory folder](permissions.md#a-memory-folder) can persist native auto-memory across disposable agents. | [Native memory](codex.md#native-memory) and memory mounts are refused. Hand work on through project files or a writable tag mount. |
| Isolate settings | All inheritance categories can be excluded. Cannot inherit `mcp`. | Must inherit `instructions`, `mcp`, `skills`, `settings`. Review these sources before launch. |
| Restrict built-in tools | Use `tools.keep: [Read]` or `tools.disable: [Write]`. Even `tools.disable: all` retains `ToolSearch`. Move any custom `--tools` startup option into [profile settings](agents.md#turning-an-agents-own-tools-off). | Use `tools.keep: [apply_patch]` or `tools.disable: [view_image]`. PAO rejects `tools.disable: all`. See [tool exclusions](#exclude-codex-tools). The default profile is read-only. Web search stays disabled. |
| Compact context | Use the [compaction policy](agents.md#compacting-an-agent) with `reader: claude-code` and `/compact`. | Use the [compaction policy](agents.md#compacting-an-agent) with `reader: codex` and `/compact`. |
| Follow a conversation | Format `claude-code`. Pao reads project JSONL transcripts. | Format `codex`. Pao needs one identifiable primary conversation once transcripts appear. An ambiguous selection blocks delivery and adoption. Relaunch excludes previous sessions from delivery. |
| Budget windows | `claude-subscription` (five-hour and weekly). | `codex-subscription` (five-hour and weekly). `codex-subscription-weekly` (weekly only). |

<!-- END generated harness comparison -->

Codex keeps the active rollout in its private home. Live output and
replay show only the text blocks of structured tool results.

**Check billing before starting.** Every Codex profile starts with
`codex -c forced_login_method=chatgpt` and uses the node user's ChatGPT
login through a named account. A bare `codex` command, which would
select API billing, is refused. A failed login stops startup without
switching to an API key.

## Prepare the node

Start with the two files in [Getting started](getting-started.md):
the node's `pao.yaml` and the Claude Code profile. The examples assume
Linux, tmux, a node user with home `/home/pao` and a node owner named
`alice`. Run the CLI checks as the node user.

```sh
claude --version
codex --version
pao config check pao.yaml
```

Sign in to Claude Code as the node user or configure
[account login](credentials.md). The starter command uses the CLI
default model. To choose one, set `startup.command` in the Claude
profile to a command such as `claude --model sonnet`.

## Add research

### Assign named ChatGPT accounts

A Codex agent signs in with the node user's own ChatGPT login, under
`$HOME/.codex`, through an account that names its workspace and the
PAO user allowed to use it. Add the accounts to `pao.yaml`. Replace the
example UUIDs with the workspace IDs for your logins. For an existing
file-backed Codex login the node user can check the selected ID locally
with `jq -r '.tokens.account_id' "$HOME/.codex/auth.json"`. Keep the
credential file private. Use the lowercase UUID only.

```yaml
# subscription accounts in pao.yaml
accounts:
  - name: work
    login_owner: alice
    metered: true
    reader: codex-subscription
    workspace_id: 11111111-1111-4111-8111-111111111111
  - name: personal
    metered: false
    workspace_id: 22222222-2222-4222-8222-222222222222
```

The node has one `login_owner`; only agents that belong to that person
start from a Codex profile. The node supplies the workspace ID. A profile
cannot set that ID directly. Leave `login` and `credentials` unset for
ChatGPT. Use `metered: true` with `reader: codex-subscription` for both
windows or `reader: codex-subscription-weekly` for weekly-only plans to
apply [budget rules](budget.md) to native limits. Omit the reader when
setting `metered: false`. [Unmetered](budget.md) means pao does not
enforce a budget for this account. Provider limits still apply. A change
to `accounts:` takes a restart of pao.

Use the login command returned by the first start. It includes
`-c forced_chatgpt_workspace_id=UUID`. Keep that option for browser
login too. Codex checks the selected workspace on startup. A workspace
ID selects a workspace, not a particular member within it. Check the
user in the sign-in flow.

### Use a ChatGPT subscription

Save this profile as `profiles/codex.yaml`. It names the account with
the login owner and shares the node user's login
([Codex guide](codex.md#4-sign-in-and-start-the-agent)). The command
accepts an optional trailing `--model MODEL` or `-m MODEL`. Choose a
model available to the login or keep the CLI default.

```yaml
# profiles/codex.yaml
account: work
share_login: true
backend: codex
tools:
  disable: []
inherit: [instructions, mcp, skills, settings]
instructions: AGENTS.md
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
```

The exact `-c forced_login_method=chatgpt` option immediately after
`codex` selects the built-in provider. pao removes inherited API keys
from the launch and requires a successful native login check. Logging
out of the shared login affects every agent using it. Codex native
memory is [not supported](codex.md#native-memory).

### Exclude Codex tools

Set `tools.disable` on a profile to replace the node default. Omit the
field to inherit it. An explicit `[]` clears the default for this profile.
For example, to keep workspace edits and exclude questions and images,
use the workspace patch configuration below and set

```yaml
tools:
  disable: [request_user_input, view_image]
```

With Codex 0.179.0, pao passes these exclusions on the command line so
project settings cannot turn the tools back on.

| Name | Effect |
| --- | --- |
| `request_user_input` or `request_user_input_async` | Removes both question tools |
| `exec_command` or `write_stdin` | Removes both shell tools. Remove `--enable shell_tool` from startup first |
| `view_image` | Removes local image viewing |
| `update_plan` | Removes plan updates |
| `web_search` | Pins web search off even if the project enables it |

`keep: [names]` turns off every tool in this table that it doesn't name.
Include both names in each pair or omit both. Always include
`apply_patch`. Pao cannot turn that tool off, so it rejects
`disable: all` for Codex. To keep shell tools off, remove
`--enable shell_tool` from startup first, as above.

In `tools.disable`, pao rejects other names, including Claude-specific
defaults and `apply_patch`. Use a read-only profile to prevent writes.
Excluding questions does not grant tool permissions or bypass hook review.
Restart the agent after changing exclusions. The daemon checks the
effective list before adopting a running session.

### Use pao tools unattended

When you enable patches or shell commands, Codex lets pao decide which
calls to its own MCP server may run. For example, an agent can report
progress on its assigned task and use a search tool granted by a tag
if the [gate](permissions.md) permits the search. Removing the tag
revokes access even when the tool is still listed in the session.

Review the agent's tags and gate rules before enabling this profile.
An action that still needs a decision from pao will wait for the operator
or be denied. The native approval setting applies only to the node's
MCP server. The default interactive profile keeps its usual prompts.

A confined auto or skip session receives the node's MCP configuration
as a read-only `.codex/config.toml` mount. It contains the endpoint and
the name of the token environment variable. The token stays out of the
file. The mount disappears with the session. Keep tag mounts outside
`.codex`. An overlapping mount or a link in place of that directory
prevents startup.

If the directory already contains files, pao preserves them and passes
the MCP configuration on the command line as before. Sessions in ask or
plan mode also use the command line. This setting does not change
sign-in or gate review.

### Read tag skills

Set `instructions: AGENTS.md` on the profile. Put the agent's role in
that file in its working directory. Pao preserves your text and updates
the list of [skills from tags](tags.md#skills). If this project already
uses `AGENTS.override.md`, name that file instead. Codex gives it priority
over `AGENTS.md` in the same directory.

The default profile has no shell for opening the listed files. To let
an agent read them without granting workspace writes, use this startup
block on Linux and restart the agent.

```yaml
startup:
  command: codex -c forced_login_method=chatgpt --sandbox read-only --enable shell_tool
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
```

A workspace with [writable shell commands](#run-shell-commands) can
already read skills.

The [same gate and Linux requirements](#run-shell-commands)
apply to both shell options. The agent can request commands that read
the workspace, including files outside the skills directory. For a skill
called `review`, an exact grant for `cat .pao/skills/review.md` lets the
agent open that file unattended. Assigning the tag grants no shell
approval. Native patches and shell writes to the workspace remain
blocked. MCP tools keep their own permissions.

### Allow patches

To let an agent edit files in its working directory, append
`--sandbox workspace-write` to the profile's startup command. For
example, use the subscription profile above with this startup block.

```yaml
startup:
  command: codex -c forced_login_method=chatgpt --sandbox workspace-write
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
```

Pao refuses a working directory reached through a symlink, the
filesystem root and directories that contain, equal or sit inside
`$HOME/.pao.codex` or the service login's `$HOME/.codex`. That private
state holds credentials, hook configuration and session history. Keep
`state_dir`, where pao makes working directories, outside both.

When pao starts a session it records a label in tmux for the agent
name, owner, backend, working directory, account and workspace. If any
of these change, pao leaves the old session running for inspection,
refuses its token and blocks new messages to it. Inspect the old pane
before explicitly restarting the agent.

Codex workspace claims also record the PAO user. Stopping a session
leaves this claim in place. Pao refuses symlinks and hard links in
place of the claim file.

Before pasting each message, pao rechecks the Codex session files,
including the generated hook and the expected command. If the check
fails, pao refuses delivery and leaves the pane running. A message
queued during compaction is checked when the queue drains. If it
fails then, pao logs a warning and discards that message. Inspect the
session and restore readiness before resending. This file check cannot
confirm which hooks a running server has loaded.

Pao checks the paths before binding the transcript and when adopting
a session after a daemon restart. A failed readiness check leaves an
existing tmux session running without adoption.

If you specify a model, put `--model MODEL` before the sandbox option.
Choose a model that provides the native `apply_patch` tool in your
installed Codex CLI. A model without that tool cannot edit through this
path. Pao does not switch models or enable a shell as a fallback.

Restart the agent after changing the profile. The hook passes each
native `apply_patch` action to pao with the full patch in `command`.
One action can create, modify or delete multiple files. Use the
`apply_patch` tool name for gate rules. Rules for `Write`, `Edit` and
`Bash` do not cover it. Treat the patch content as sensitive when
choosing who can see approval requests.

Codex runs with native approvals set to `never` in this profile. It
rejects patches outside the workspace without prompting to expand
access. Pao still applies its [permission modes](permissions.md) and
gate rules. An allowed patch can run without interaction. Only a task's
one-off receives a task's [standing authorization](tasks.md#running-unattended).
Use this only for reviewed projects and trusted agents. Project
settings are still inherited. Shell tools remain disabled, so this
option alone does not let the agent run a test command.

### Run shell commands

On a Linux node, append `--enable shell_tool` after the workspace option
to let a trusted agent apply a patch and run a test in one turn.

```yaml
startup:
  command: codex -c forced_login_method=chatgpt --sandbox workspace-write --enable shell_tool
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
```

Restart the agent. Keep the existing provider and model selection.
The adapter translates these two options into a custom Codex permissions
profile. It allows workspace writes and minimal system reads, including
the native Codex executable and the public proxy certificates.
Use a native Linux executable or the npm distribution on the node PATH.
User-installed tools, dependency caches and toolchains outside the
workspace may be unavailable. Prepare dependencies in the workspace.
The adapter disables shell snapshots, login shells and interactive TTY
input. Confined commands can use the agent's egress proxy. The shell
inherits a fixed list of basic variables plus the proxy addresses,
certificate paths and tag-granted injection placeholders. Only the proxy
substitutes the credentials on matching requests. A shell outside the
node's network namespace keeps the core environment and networking disabled.

Pao checks the native command as `Bash` in the working directory.
Use the normal [command approvals](permissions.md) for unattended work.
For example, an exact approval for `make test` covers that invocation.
A different target needs its own authorization. The patch and command
are separate gate decisions. An approved build can execute **any code
in the project**, including a Makefile the agent just edited. Review
the project, its inherited settings and its tools before granting access.
Keep secrets out of the workspace. The command sandbox does not isolate
the Codex process itself, hooks or MCP servers from the node user.

### Give the agent a credential

Agents do not inherit pao's own environment. A credential reaches an
agent's shell commands through proxy injection, by a tag it carries. Add
the tag and the secret to `pao.yaml`, merging into any existing `tags`
and `secrets`. Give the daemon the token as `PAO_RESEARCH_GH` through its
protected service environment. Keep the value out of YAML and argv.

```yaml
# additions to pao.yaml
tags:
  research: {}
secrets:
  - name: research-gh
    env: PAO_RESEARCH_GH
    inject:
      hosts: [api.github.com]
      env: GH_TOKEN
    tags: [research]
```

The [proxy](tasks.md) substitutes the token for a placeholder on requests
to that host from agents carrying the `research` tag. Check who can grant
that tag.

### Start the agent

Check the configuration and restart pao so it reads the accounts. Then
start the agent from the profile, with its tag:

```sh
pao config check pao.yaml
pao spawn codex --name research --tag research
```

You can also use **Start an agent** on the **Agents** page. Pao makes the
working directory on first launch. Find it on the **Agents** card or run
`pao agent workdir research` on the node. To work on an existing project,
[mount it by tag](permissions.md#a-tags-folders) inside the home.

## Verify both agents

`pao config check` checks the schema and backend requirements. It cannot
verify a model entitlement or sign-in. Start or restart
[the service](running.md) with `PAO_TOKEN`, and give the operator CLI
`PAO_TOKEN`. Start the Claude Code agent too if it is not running:

```sh
pao spawn claude-code --name notes
```

If the Codex login is missing, startup stops with a login command.
Expand **Sign-in help** on the agent’s card to see the current guidance
again after leaving or refreshing the page.

Run the command pao prints as the node user in a private terminal.
Keep any workspace option. The login directory differs from the working
directory printed by `pao agent workdir`.

Follow the CLI link and enter the one-time code yourself. Keep the code
private. For browser sign-in on the node omit `--device-auth`. See
[Codex authentication](https://developers.openai.com/codex/auth/) for
device-login availability. Check that status reports ChatGPT. If the
native login check fails during startup, pao returns a sign-in command
for that agent even if its tmux pane has closed. To check the login,
repeat the supplied command with `login status` in place of
`login --device-auth`.

Codex stores and refreshes the session in `$HOME/.codex` across agent
and node restarts. Treat `auth.json` as a secret. Keep it private (0600)
and the directory private (0700). Never copy rotating credentials between
agents. Processes with the same OS access may read the file. Use only
trusted agents. For reauthentication stop all agents using that login
before signing in again.

Once credentials are ready, run `pao agent start research`. Codex agents
start with a managed hook. Check `pao agents` for two running agents.
Open each chat in its own terminal.

```sh
pao chat --to notes
pao chat --to research
```

Ask notes to reply with `notes-one` and research with `research-two`.
Check each reply arrives in the intended chat exactly once. Restart the
daemon with tmux sessions preserved and try fresh phrases. The sessions
should continue without replaying the old replies.

A **stale link** badge means pao has yet to confirm a new tool connection
from that agent. Ask it to use a harmless read tool it already has, then
refresh **Agents**. In the [local test](design/runtime-tests.md#real-cli-smoke-tests),
Codex 0.179.0 reconnected when pao had lost the old MCP session. If the
link still fails, inspect the terminal and restart the agent if needed.
Check what completed before repeating any interrupted action.

## Schedule work for research

Budget-gated tasks need the profile's [named account](#assign-named-chatgpt-accounts)
to have headroom. A profile that names no account is noted by
`pao config check`: no task's one-off starts from it.

After sign-in and startup, use an ordinary [trigger](tasks.md#triggers).
For this example, enable [workspace patches](#allow-patches) and check
the gate rules for the intended edits. Keep the `research` tag unique
to this agent if you need it to receive every run. The dispatcher
checks the selected profile, tags and available budget.

```yaml
# research-summary.yaml
name: research-summary
signal:
  kind: time
  daily: "07:30"
task:
  profile: codex
  title: Summarize the research notes
  description: Read notes.md and update summary.md with the outstanding questions.
  done: The summary matches the current notes.
  tags: [research]
```

Set it with `pao triggers set research-summary.yaml`. Use
`pao triggers show research-summary` to find the last task and
`pao tasks show TASK_ID` to check the assignee and status reports.
A run given to the running `research` agent uses its existing working
directory. Omit checkout attachments, which require a one-off. A schedule
grants no extra permissions to a running agent. Actions that still need
approval can interrupt unattended work.

If a Codex turn fails after reporting `running`, check `pao tasks list`
for [`running (interrupted)`](tasks.md#recovering-an-interrupted-turn). Inspect the
task log with `pao tasks show TASK_ID`. Pao adds an interruption warning
when exactly one running task matches the assignee, thread and failed
turn from its latest report. Missing metadata, a later log entry or an
ambiguous match can prevent that warning. The warning leaves the task
status and assignment unchanged. Pao does not resend the brief.

When pao takes back a surviving session after a restart, it checks
the active transcript for failed turns tied to outstanding running
reports. This can recover a warning written while pao was down. It
does not resend old messages or replay work. If the first lookup is
ambiguous, pao treats messages already present when it identifies the
transcript as history. Check those messages in the session. If the pane
was lost or the transcript cannot be verified, check the task and files
manually.

Attach to the agent and inspect the files it touched. A change
may already be on disk. After restoring access, ask the assignee to
verify the existing work and report on that task ID before starting
another run.

## Compatibility and troubleshooting

Both use tmux and pao's gate. [Permission modes](permissions.md) govern
pao decisions. The default Codex profile uses native on-request approval.
Enabling patches or shell commands sets native approval to `never` so
Codex refuses requests to expand the sandbox. Codex sessions use only the
managed pao gate. Check tool enforcement with the installed version
before granting unattended access.

On Linux, when the npm launcher is under the node user's home, pao
runs the platform executable directly for login checks and the terminal
in every mode. A sandboxed session restores that executable read-only
inside the masked home. If the npm package has missing, linked or ambiguous
platform binaries, install the standalone native CLI on the node PATH.

- **Upgrading.** Run the config check before and after the upgrade. A
  node that still has agent files is refused: see
  [moving from agent files](agents.md#moving-from-agent-files). Legacy
  hook commands missing a backend name now fail closed. Restart those
  agents to regenerate the hook. Named Claude hooks need no rewrite.
- **Tool exclusion error**. Check node defaults. The Codex profile's
  explicit empty list replaces them for Codex alone. If those exclusions
  are mandatory, use an adapter that can enforce them.
- **Startup timeout**. Inspect the pane with `pao attach research`. Check
  the gate policy and model, the login status in `$HOME/.codex` and access
  to `chatgpt.com` and `auth.openai.com`. A session whose trust cannot
  be verified is left running without adoption. Inspect it before
  restarting with `pao agent restart research`, which starts a new session.
- **Missing output**. Check the node log, ownership and transcript path.
  Keep Codex directories private (0700). PAO checks the session ID in
  the filename against the first record and verifies the working directory.
  It skips native subagent transcripts. Multiple primary conversations
  pause mirroring. Preserve the files and establish which session owns them
  before moving any aside.
