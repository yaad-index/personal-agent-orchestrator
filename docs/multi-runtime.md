# Claude Code and Codex on one node

## Compare workflows

Both backends support configured agents with a persistent workspace,
chat, scheduled tasks and an attachable tmux pane. If each task needs
a fresh checkout, use a recipe. Adding the Codex template
below leaves existing Claude Code logins, recipes and gate rules in place.

<!-- BEGIN generated harness comparison -->

| Workflow | [Claude Code](claude-code.md) | [Codex with ChatGPT](codex.md) |
|---|---|---|
| Sign in | Agents can share the service user's CLI login or use [account login tokens](claude-code.md#2-choose-how-it-signs-in). | Sign in separately per home or [choose the service login](codex.md#share-your-native-login) for individual agents on the same account. |
| Use an existing project | Let pao assign the home and [mount a project by tag](permissions.md#a-tags-folders). | Use the [same mount setup](codex.md#7-mount-an-existing-project). Keep private Codex state outside the project. Each agent needs a separate workdir. |
| Run unattended | Pao supplies the gate hook. Its rules and the agent's mode govern each call. | For configured agents, review the generated gate hook in the pane before unattended use and again if it changes. Auto and skip cannot accept that review. |
| Edit and test | Authorize the file tools and shell commands the job needs. | Enable [patches](#allow-patches-in-a-configured-workspace) and [commands](#run-commands-in-a-configured-workspace). Authorize `apply_patch` and `Bash` separately. Confined commands use the agent's egress proxy. |
| Schedule an existing agent | Use an account with enough budget headroom. | [Pin a named workspace](#schedule-work-for-research) before first launch. Match the budget reader to the account's limit windows. |
| Start a temporary agent | [Recipes](agents.md#recipes) support manual launches and scheduled one-offs, including checkout attachments and harvests. | [Read-only reviewers](codex.md#read-only-recipes) use a shared ChatGPT login and a managed gate in a confined workspace. |
| Grant tools and skills | Tags grant tools and list skills in the agent's instructions. | Tags also apply. Allow [skill file reads](#read-tag-skills-in-a-configured-workspace) for the skills listed in `AGENTS.md`. |
| Carry memory between tasks | A [memory folder](permissions.md#a-memory-folder) can persist native auto-memory across disposable agents. | A writable memory tag enables [native memory](codex.md#native-memory) automatically for configured agents. Use `--enable memories` for private memory. Tested summary reuse across agents and extraction after restart. |
| Isolate settings | All inheritance categories can be excluded. Cannot inherit `mcp`. | Must inherit `instructions`, `mcp`, `skills`, `settings`. Review these sources before launch. |
| Restrict built-in tools | Use `tools.keep: [Read]` or `tools.disable: [Write]`. Even `tools.disable: all` retains `ToolSearch`. Move any custom `--tools` startup option into [template settings](agents.md#turning-an-agents-own-tools-off). | Use `tools.keep: [apply_patch]` or `tools.disable: [view_image]`. PAO rejects `tools.disable: all`. See [tool exclusions](#exclude-codex-tools). The default profile is read-only. Web search stays disabled. |
| Compact context | Use the [compaction policy](agents.md#compacting-an-agent) with `reader: claude-code` and `/compact`. | Use the [compaction policy](agents.md#compacting-an-agent) with `reader: codex` and `/compact`. |
| Follow a conversation | Format `claude-code`. Pao reads project JSONL transcripts. | Format `codex`. Pao needs one identifiable primary conversation once transcripts appear. An ambiguous selection blocks delivery and adoption. Relaunch excludes previous sessions from delivery and keeps them for extraction only when memory is enabled in the same folder. |
| Budget windows | `claude-subscription` (five-hour and weekly). | `codex-subscription` (five-hour and weekly). `codex-subscription-weekly` (weekly only). |

<!-- END generated harness comparison -->

Codex keeps the active rollout in its private home. Live output and
replay show only the text blocks of structured tool results.

**Check billing before starting.** Use `codex -c forced_login_method=chatgpt`
at the start of the subscription command. A bare `codex` command selects
[API billing](#use-an-api-key) in pao. A failed subscription login stops
startup without switching to an API key.

## Prepare the node

Start with the three files in [Getting started](getting-started.md)
for the node, the Claude Code template and the `notes` agent. The examples
assume Linux, tmux, a node user with home `/home/pao` and an operator named
`alice`. Run the CLI checks and create the directories as the node user.

```sh
claude --version
codex --version
mkdir -p /srv/agents/notes
pao config check pao.yaml
```

The check should report one agent. Sign in to Claude Code as the node user
or configure [account login](credentials.md). The starter command uses the
CLI default model. To choose one, set `startup.command` in the Claude
template to a command such as `claude --model sonnet`.

## Add research

Choose one template below for `profiles/codex.yaml`. Review the workdir
and its parents before launch. The adapter marks the project trusted.
Both commands accept an optional trailing `--model MODEL` or `-m MODEL`.
Choose a model available to the login or keep the CLI default.

### Use a ChatGPT subscription

Use this template for native ChatGPT sign-in. Skip the API key section
and [create the agent](#create-the-agent). No API key or PAO account
login is required.

```yaml
# profiles/codex.yaml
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
from the launch and requires a successful native login check. A plain
`codex` command still selects API billing. Stop an existing agent before
switching modes. Logging out of a shared login affects every agent using it.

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

In an automatically assigned home, a confined auto or skip session
receives the node's MCP configuration as a read-only
`.codex/config.toml` mount. It contains the endpoint and the name of
the token environment variable. The token stays out of the file.
The mount disappears with the session. Keep tag mounts outside
`.codex`. An overlapping mount or a link in place of that directory
prevents startup.

If the directory already contains files, pao preserves them and passes
the MCP configuration on the command line as before. Explicit working
directories, sessions in ask or plan mode and unconfined sessions also
use the command line. This
setting does not change sign-in or gate review.

### Read tag skills in a configured workspace

Set `instructions: AGENTS.md` on the template. Put the agent's role in
that file in its working directory. Pao preserves your text and updates
the list of [skills from tags](tags.md#skills). If this project already
uses `AGENTS.override.md`, name that file instead. Codex gives it priority
over `AGENTS.md` in the same directory.

The default profile has no shell for opening the listed files. To let
a configured agent read them without granting workspace writes, use
this startup block on Linux and review the changed hook after restart.

```yaml
startup:
  command: codex -c forced_login_method=chatgpt --sandbox read-only --enable shell_tool
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
```

For API billing, append `--sandbox read-only --enable shell_tool` after
the model in the API template. A workspace with [writable shell
commands](#run-commands-in-a-configured-workspace) can already read skills.

The [same gate and Linux requirements](#run-commands-in-a-configured-workspace)
apply to both shell options. The agent can request commands that read
the workspace, including files outside the skills directory. For a skill
called `review`, an exact grant for `cat .pao/skills/review.md` lets the
agent open that file unattended. Assigning the tag grants no shell
approval. Native patches and shell writes to the workspace remain
blocked. MCP tools keep their own permissions.

### Allow patches in a configured workspace

To let a configured agent edit files in a dedicated, trusted working
directory, append `--sandbox workspace-write` to its startup command.
For example, use the subscription template above with this startup block.

```yaml
startup:
  command: codex -c forced_login_method=chatgpt --sandbox workspace-write
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
```

If you set a workdir for patches or shell commands, create it before
launch and use its canonical absolute path. Pao refuses symlinked
paths, the filesystem root and directories that contain, equal or
sit inside `$HOME/.pao.codex`. That private tree holds credentials,
hook configuration and session history. A sibling project such as
`$HOME/projects/research` is fine.

When pao starts a session it records a label in tmux for the agent
name, owner, backend, working directory, account and workspace. If any
of these change, pao leaves the old session running for inspection,
refuses its token and blocks new messages to it. Inspect the old pane
before explicitly restarting the agent. Sessions launched before this
check have no label and retain the previous adoption behavior. Restart
them before reassigning an agent.

New Codex workspace claims also record the PAO user. Stopping a session
leaves this claim in place. If you change the user, omit the workdir and
transcript path so pao assigns a separate home, or choose a fresh explicit
workdir. The original login and history stay with the original workspace.

Older claims only record the agent name and any subscription workspace
binding. Pao leaves those claims unchanged. They cannot detect a change
of user for the same explicit workdir. Never reuse an older explicit
workdir for a different user. Pao refuses symlinks and hard links in
place of the claim file. [Issue #723](https://github.com/yaad-index/personal-agent-orchestrator/issues/723) tracks migration of older claims.

Before pasting each message, pao rechecks the Codex session files,
including the reviewed hook and the expected command. If the check
fails, pao refuses delivery and leaves the pane running. A message
queued during compaction is checked when the queue drains. If it
fails then, pao logs a warning and discards that message. Inspect the
session and restore readiness before resending. This file check cannot
confirm which hooks a running server has loaded.

Pao checks the paths before binding the transcript and when adopting
a session after a daemon restart. A failed readiness check leaves an
existing tmux session running without adoption. Stop that session
before changing the workdir. Update the [transcript path](agents.md#running-a-configured-codex-agent)
for the new directory, then sign in there if needed and review the hook.

If you specify a model, put `--model MODEL` before the sandbox option.
API profiles can also append the sandbox option to their existing
command. The option does not change the billing method. Choose a model
that provides the native `apply_patch` tool in your installed Codex CLI.
A model without that tool cannot edit through this path. Pao does not
switch models or enable a shell as a fallback.

Stop and restart the agent after changing the template. Attach and
review the changed hook before sending work. The hook passes each
native `apply_patch` action to pao with the full patch in `command`.
One action can create, modify or delete multiple files. Use the
`apply_patch` tool name for gate rules. Rules for `Write`, `Edit` and
`Bash` do not cover it. Treat the patch content as sensitive when
choosing who can see approval requests.

Codex runs with native approvals set to `never` in this profile. It
rejects patches outside the workspace without prompting to expand
access. Pao still applies its [permission modes](permissions.md) and
gate rules. An allowed patch can run without interaction. Configured
agents do not receive a one-off task's [standing authorization](tasks.md#running-unattended).
Use this only for reviewed projects and trusted agents. Project
settings are still inherited. Shell tools remain disabled, so this
option alone does not let the agent run a test command.

### Run commands in a configured workspace

On a Linux node, append `--enable shell_tool` after the workspace option
to let a trusted configured agent apply a patch and run a test in one turn.

```yaml
startup:
  command: codex -c forced_login_method=chatgpt --sandbox workspace-write --enable shell_tool
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
```

Let pao assign the home. If you specify a directory yourself, use its
real absolute path and keep it separate from private Codex state.
Restart the agent and review the changed hook. Keep the existing
provider and model selection.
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

Pao checks the native command as `Bash` in the configured directory.
Use the normal [command approvals](permissions.md) for unattended work.
For example, an exact approval for `make test` covers that invocation.
A different target needs its own authorization. The patch and command
are separate gate decisions. An approved build can execute **any code
in the project**, including a Makefile the agent just edited. Review
the project, its inherited settings and its tools before granting access.
Keep secrets out of the workspace. The command sandbox does not isolate
the Codex process itself, hooks or MCP servers from the node user.
This profile requires an operator-owned project.

### Assign named ChatGPT accounts

For one agent you can leave `account` unset and use its private login as
above. To pin agents to particular ChatGPT workspaces, add accounts to
`pao.yaml`. Replace the example UUIDs with the workspace IDs for your
logins. For an existing file-backed Codex login the node user can check
the selected ID locally with
`jq -r '.tokens.account_id' "$CODEX_HOME/auth.json"` in the intended
home. Keep the credential file private. Use the lowercase UUID only.

```yaml
# subscription accounts in pao.yaml
accounts:
  - name: work
    metered: true
    reader: codex-subscription
    workspace_id: 11111111-1111-4111-8111-111111111111
  - name: personal
    metered: false
    workspace_id: 22222222-2222-4222-8222-222222222222
```

Set `account: work` at the top level of the subscription template for
its default. Set `account: personal` at the top level of an agent file
to override it. The node supplies the workspace ID. A template or agent
cannot set that ID directly. A named subscription requires this field
on the selected account. Keep API and Claude profiles on separate
accounts without a workspace ID. Leave `login` and `credentials` unset for ChatGPT.
Use `metered: true` with `reader: codex-subscription` for both windows
or `reader: codex-subscription-weekly` for weekly-only plans to apply
[budget rules](budget.md) to native limits. Use separate account names
for members with independent allowances, even in one workspace.
Omit the reader when setting `metered: false`.
[Unmetered](budget.md) means pao does not enforce a budget for this
account. Provider limits still apply.

Use the login command returned by the first start. It includes
`-c forced_chatgpt_workspace_id=UUID`. Keep that option for browser
login too. Codex checks the selected workspace on startup. A workspace
ID selects a workspace, not a particular member within it. Check the
user in the sign-in flow.

Each agent needs a separate trusted workdir. By default each CLI signs
in and refreshes independently. To share the node user's native login
among your own agents, set [login_owner](codex.md#share-your-native-login)
on the account and `share_login: true` on each participating agent.
New workdir claims include the agent, PAO user,
account name and workspace ID. To change one, stop the agent first, preserve its
history, and use a fresh workdir with the matching transcript path.
This also applies when pinning a previously unnamed login. Run
`pao config check pao.yaml` before restarting. Check the selected login.
Never edit the owner file or copy a login to force a match.

### Use an API key

Copy the [API template](agents.md#running-a-configured-codex-agent).
Give it through proxy injection. Add this top-level entry to `pao.yaml`, merging into any existing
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
that tag. Agents set unconfined run as the same OS user and can reach
that user's files. Use separate OS identities for mutually untrusted workloads.

Agents do not inherit pao's own environment, so setting `OPENAI_API_KEY`
for the pao service does not reach them. The secret above, carried by the
agents' tag, is the way to give it.

### Create the agent

Create `agents/research.yaml` beside `agents/notes.yaml`. Leave
`workdir` and `transcript` unset for a [pao-assigned agent home](agents.md#running-a-configured-codex-agent).
Pao creates the directory on first launch. Find it on the **Agents**
card or run `pao agent workdir research` on the node. To work on an
existing project, [mount it by tag](permissions.md#a-tags-folders)
inside the home.

```yaml
# agents/research.yaml
name: research
profile: codex
user: alice
tags: [alice, research]
```

### Explicit paths for older builds

If your build requires both paths, create `/srv/agents/research` first
and append these fields to the agent file above. This example assumes
the service user's home is `/home/pao` and the workdir is exactly as
shown. On builds with automatic path assignment you can set just
`workdir` and let pao derive the transcript path.

```yaml
workdir: /srv/agents/research
transcript:
  path: /home/pao/.pao.codex/eb88d920400dc361a29f871720f4e5c207c678152eed0612d2fb0f16c298c2b1
```

## Verify both agents

Run `pao config check pao.yaml` again as the node user. Expect two agents.
This checks the schema and backend requirements. It cannot verify a model
entitlement or sign-in. Start or restart [the service](running.md) with
`PAO_TOKEN`. Add the provider variable only for API key profiles. Give the
operator CLI `PAO_TOKEN`. On a fresh node grant access to Alice's agents.

```sh
pao access grant operator --tag alice
pao agent start notes
```

For a subscription agent, run `pao agent start research` once to prepare
its private directory. You can also choose **Start** on the **Agents**
page. If the login is missing, startup stops with a login command. Expand
**Sign-in help** on the agent’s card to see the current guidance again
after leaving or refreshing the page.

Run the command pao prints as the node user in a private terminal.
Keep the supplied `CODEX_HOME` and any workspace option. The private
login directory differs from the working directory printed by
`pao agent workdir`.

Follow the CLI link and enter the one-time code yourself. Keep the code
private. For browser sign-in on the node omit `--device-auth`. See
[Codex authentication](https://developers.openai.com/codex/auth/) for
device-login availability. Check that status reports ChatGPT. If the
native login check fails during startup, pao returns a sign-in command
for that agent even if its tmux pane has closed. To check the login,
repeat the supplied command with `login status` in place of
`login --device-auth`.

Codex stores and refreshes the session in this home across agent and node
restarts. Treat `auth.json` as a secret. Keep it private (0600) and the
directory private (0700). With a private login, sign in per workdir. Never
copy rotating credentials between agents. Processes with the same OS
access may read the file. Use only trusted agents. For reauthentication
stop all agents using that login before signing in again. Use `codex logout`
with the same private `CODEX_HOME` to remove that login.

For either mode, run `pao agent start research` once credentials are ready.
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

A **stale link** badge means pao has yet to confirm a new tool connection
from that agent. Ask it to use a harmless read tool it already has, then
refresh **Agents**. In the [local test](design/runtime-tests.md#real-cli-smoke-tests),
Codex 0.179.0 reconnected when pao had lost the old MCP session. If the
link still fails, inspect the terminal and restart the agent if needed.
Check what completed before repeating any interrupted action.

## Schedule work for research

For budget-gated tasks, assign a [named account](#assign-named-chatgpt-accounts)
with available headroom **before first launch**. For example, add
`account: work` to `agents/research.yaml` after configuring the matching
workspace in `pao.yaml`. An unnamed login can chat but has no budget
headroom. Pinning an existing unnamed login requires a fresh workdir.

After sign-in and hook review, use an ordinary [trigger](tasks.md#triggers).
For this example, enable
[workspace patches](#allow-patches-in-a-configured-workspace) and check
the gate rules for the intended edits. Keep the `research` tag unique
to this agent if you need it to receive every run. The dispatcher
chooses by tags and available budget, so another agent or recipe with
the same tags could otherwise receive the task.

```yaml
# research-summary.yaml
name: research-summary
signal:
  kind: time
  daily: "07:30"
task:
  title: Summarize the research notes
  description: Read notes.md and update summary.md with the outstanding questions.
  done: The summary matches the current notes.
  tags: [research]
```

Set it with `pao triggers set research-summary.yaml`. Use
`pao triggers show research-summary` to find the last task and
`pao tasks show TASK_ID` to check the assignee and status reports.
Each run uses the configured agent's existing workspace. Omit checkout
attachments, which require a one-off. A schedule grants no extra
permissions to a configured agent. Actions that still need approval
can interrupt unattended work.

If a Codex turn fails after reporting `running`, the task can still show
`running` even though the agent has stopped working on it. Check the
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
Codex refuses requests to expand the sandbox. Auto and skip
cannot accept a new or changed hook. Check tool enforcement with the
installed version before granting unattended access.

On Linux, when the npm launcher is under the node user's home, pao
runs the platform executable directly for login checks and the terminal
in every mode. A sandboxed session restores that executable read-only
inside the masked home. If the npm package has missing, linked or ambiguous
platform binaries, install the standalone native CLI on the node PATH.

- **Upgrading Claude**. Keep the existing split template and agent files.
  Run the config check before and after the upgrade. If it reports the
  old combined format, split the files with pao 0.22.0 before upgrading.
  Legacy hook commands missing a backend name now fail closed. Restart
  those agents to regenerate the hook. Named Claude hooks need no rewrite.
- **Tool exclusion error**. Check node defaults. The Codex template's
  explicit empty list replaces them for Codex alone. If those exclusions
  are mandatory, use an adapter that can enforce them.
- **Startup timeout**. Inspect the pane with `pao attach research`. Check
  hook review and model. For subscriptions check login status in the private home and access to `chatgpt.com` and `auth.openai.com`. For API profiles check the key and tag. A session whose trust cannot
  be verified is left running without adoption. Inspect it before
  restarting with `pao agent restart research`, which starts a new session.
- **Missing output**. Check the node log, ownership and transcript path.
  Keep Codex directories private (0700). PAO checks the session ID in
  the filename against the first record and verifies the working directory.
  It skips native subagent transcripts. Multiple primary conversations
  pause mirroring. Preserve the files and establish which session owns them
  before moving any aside. Avoid sharing workdirs between agents.
