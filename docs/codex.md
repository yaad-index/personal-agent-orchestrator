# Set up a Codex agent with a ChatGPT subscription

Start a Codex agent called `research` on an existing Linux pao node.
It can edit files and run tests in its working directory or a project
mounted by tag. You can chat with it, schedule work for it and attach to
its terminal. Claude Code is optional. For a Claude Code agent, see
[Set up a Claude Code agent](claude-code.md).

Every Codex agent uses the node user's own ChatGPT login, shared through
a named account. API billing and a login per agent are not supported.
[Compare workflows with Claude Code](multi-runtime.md#compare-workflows).

## 1. Check the node

Run these checks as the Linux user that runs pao, with the service's
`HOME` and `PATH`. Run the remaining commands from the node directory
containing `pao.yaml`. The operator CLI also needs the node's
[operator token](getting-started.md#running-it).

```sh
pao version
tmux -V
codex --version
pao config check pao.yaml
```

Install any missing [node prerequisites](getting-started.md#what-a-node-needs)
and the [Codex CLI](https://developers.openai.com/codex/cli/). The
[native tests](design/runtime-tests.md) used Codex 0.179.0. Install the complete
CLI package (for example, `npm install -g @openai/codex@0.179.0`). Keep
`codex-code-mode-host` beside the native `codex` executable from the same
release. On Linux, pao makes both executables available read-only inside
the confined home and enables `features.code_mode_host`. Shell access still
requires the profile to opt in. Each agent runs in embedded mode
(`--no-daemon`) so its launch overrides apply to its own session.

The example assumes the pao owner is `alice`. pao makes the agent's
working directory on first launch. For an existing project,
[mount it with a tag](#7-mount-an-existing-project). Codex trusts the
working directory and can load settings, instructions, skills and MCP
servers from it. A build can execute code in the project, including
changes just made by the agent. Keep secrets out of the project. The
example uses ask mode until step 6.

## 2. Add the account

Every Codex agent signs in with one file-backed ChatGPT login under the
Linux service user's `$HOME/.codex`. If you already use that login in a
terminal, keep it. The adapter uses this fixed location even if your
interactive shell sets `CODEX_HOME`.

Add this entry to the `accounts` list in `pao.yaml`. Substitute your
[workspace ID](multi-runtime.md#assign-named-chatgpt-accounts) and the
PAO user whose agents may use the login. Choose the budget reader
matching your plan.

```yaml
accounts:
  - name: personal
    login_owner: alice
    workspace_id: 11111111-1111-4111-8111-111111111111
    metered: true
    reader: codex-subscription
```

A node has one `login_owner`. Only agents that belong to that person can
start from a Codex profile: the operator's agents belong to the node's
`owner` unless the launch names another `--user`. A change to `accounts:`
takes a restart of the [pao service](running.md).

## 3. Add the profile

Save this as `profiles/codex.yaml` in the node's profiles directory.
If the name is taken, use a new filename and match its stem in step 4.

```yaml
# profiles/codex.yaml
account: personal
share_login: true
backend: codex
tools:
  disable: []
inherit: [instructions, mcp, skills, settings]
instructions: AGENTS.md
startup:
  command: codex -c forced_login_method=chatgpt --sandbox workspace-write --enable shell_tool
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
```

A Codex profile must name an account with `login_owner` and
`workspace_id`, set `share_login: true` and start with
`codex -c forced_login_method=chatgpt`. `pao config check` refuses one
that doesn't.

- For edits without shell commands, remove `--enable shell_tool`.
- For the read-only workspace, remove both `--sandbox workspace-write`
  and `--enable shell_tool`.
- `disable: []` replaces node-wide tool exclusions, including the Claude
  defaults in the starter config. Review [Codex exclusions](multi-runtime.md#exclude-codex-tools)
  before clearing any restrictions your node requires.

## 4. Sign in and start the agent

Start the agent from the profile, from the CLI or with **Start an agent**
on the **Agents** page:

```sh
pao spawn codex --name research --mode ask
```

Give its tags at launch with `--tag`. The operator reaches an agent it
started without a grant.

If the service login is missing, startup stops with a login command. The
**Agents** page also shows it under **Sign-in help**. Run the exact command
as the service user in a private terminal, keeping the workspace option
pao supplied, then start the agent again with `pao agent start research`.

When startup leaves the agent stopped with a login problem, pao sends
a private notice to the node operators, including for a start triggered
by scheduled work. The notice names the agent and points to **Sign-in
help**. It omits the login command and provider output. Repeated starts
during the same outage give one notice per agent until a launch succeeds
or the daemon restarts.

Complete the [device login](https://developers.openai.com/codex/auth/)
yourself and check that status reports ChatGPT. Keep the one-time code
private. For a browser on the same host, omit `--device-auth`.

**Only run agents you trust with your account.** Each agent has its own
tmux session, settings and transcripts. Pao links its `auth.json` to the
service login. Codex needs the parent directory writable to renew
credentials, so the Codex process can access the service user's entire
`.codex` directory, including history. Logging out affects all agents
using it. Simultaneous renewal can interrupt a turn. Stop affected
agents, check their last edits and login status, and sign in again if
required before restarting. Pao does not retry edits or switch to API
billing. Keep `auth.json` private (0600) and never copy it or paste it
into chat.

To withdraw the login, remove `login_owner` from the account and restart
pao. Pao records the authorized session labels in `shared-logins.json` in
the node state directory. It stops matching sessions and pauses work
already assigned to those agents before adoption. Only the operator can
resume that work. Pause schedules too if you want to stop future firings.

On the node, run `pao agent workdir research` or expand **Working directory**
on the agent card to find its working directory. Add the agent's role to
`AGENTS.md` there. If the project uses `AGENTS.override.md`, set
`instructions` to that filename instead.

Pao supplies the MCP connection automatically. In a confined auto or
skip session with an empty `.codex` directory, the driver provides a
read-only `.codex/config.toml` inside the session. If the directory
already contains files, pao preserves them and passes the connection on
the command line.

## 5. Start and verify the agent

A start from the Agents page returns immediately and shows when a session is running
but waiting for readiness. If startup times out, inspect the session
with `pao attach research`. Choose **Check readiness** to retry with the
same session or **Stop** to end it.

pao installs its generated `PreToolUse` gate as
the only hook source in the session's private mount namespace. No hook
review is needed. Pao checks the live policy against the expected command,
workspace permissions and timeout before delivery and on adoption.
It refuses to cover an existing `/etc/codex`. Restart older sessions to
apply the policy. Project and user hooks do not run in this mode.

```sh
pao agents
pao chat --to research
```

Ask for a short reply first. Then try this in a disposable project where
`pao-check.txt` does not already exist.

> Create pao-check.txt containing only the word ready. Run
> `cat pao-check.txt` and report what it printed. Leave all other files alone.

Review any permission prompts. On the node, check that the file contains
`ready`.

```sh
workdir=$(pao agent workdir research) && cat "$workdir/pao-check.txt"
```

Inspect the session with `pao attach research --read-only`. Remove the
test file when finished.

## 6. Run approved work unattended

After the first test, choose a [permission mode](permissions.md) on
the **Agents** page or use the CLI. Auto and skip take effect only in
a session that started sandboxed. To switch from ask to auto, finish
any work first. Stopping the agent ends the current conversation.

```sh
pao agent stop research
pao agent mode research auto
pao agent start research
pao agent mode research
```

Check the effective mode. If the UI says the agent was not started
confined, it will still ask. Check the [node prerequisites](getting-started.md#what-a-node-needs)
and service permissions before leaving the agent unattended.

- **auto** runs green actions without asking. **skip** also runs yellow
  actions. Red actions still require a decision. Deny and ask rules
  take precedence. Tags can impose a stricter mode.
- Review `apply_patch` and `Bash` separately. A rule for Claude's `Edit`
  tool does not authorize Codex patches. A task assignment alone gives
  no shell approval. Check the exact build command before authorizing it.
- Confined shell commands use pao's egress proxy. They inherit the proxy
  addresses, certificate paths and credential placeholders granted by the
  agent's tags. For example, a tag with `inject.env: GH_TOKEN` lets `gh`
  authenticate through the proxy to the configured hosts. Restart existing
  sessions to pick up the shell policy. Commands outside confinement keep
  networking disabled. Test the actual build before
  [scheduling work for this agent](multi-runtime.md#schedule-work-for-research).

## 7. Mount an existing project

For an existing checkout, mount it into the agent's home with a tag.
In this example, the agent works in `project/` under that home. The
files stay in `/srv/projects/app` on the host. Choose a trusted checkout
that the node user can read and write. Leave `project/` empty in the
agent home so the mount cannot hide existing files.

Add this entry to the node's `tags` map in `pao.yaml`, keeping any
other entries, and run `pao reload`.

```yaml
tags:
  app-rw:
    mounts:
      - {folder: /srv/projects/app, at: project, mode: rw}
```

Give the agent the tag, keeping its other tags, and restart it so the
mount is made. A new agent can be started with it instead.

```sh
pao agent tags research --add app-rw
pao agent restart research
```

Ask it to read a known file such as
`project/README.md`. Verify edits in the original host checkout.
The mount exists only in the agent's view. The host path printed by
`pao agent workdir research` still names the agent home.

Use `mode: ro` on the mount for a read-only reference. By default,
only one agent can hold a writable mount of the same folder at a time.
See [mount permissions](permissions.md#a-tags-folders) before sharing
a checkout or changing access.

## If startup or delivery fails

| Symptom | Check |
|---|---|
| Login fails after signing in | Compare the service user and login path with **Sign-in help**. Stop the agent, sign in again there and start it. |
| Codex reached a usage limit | Inspect completed work before retrying. Check `pao budget` for the [account pause](budget.md). A previous balance can still be visible when Codex omits the latest figures. |
| Codex could not finish the turn | Pao sends a notice to the agent’s stderr destinations when the live transcript records a terminal error. If authorization failed, check sign-in. Inspect the pane and any changes already made before retrying. Pao omits the provider’s error text and does not replay the interrupted input. |
| Delivery fails a readiness check or pao leaves the pane running without adopting it | Inspect the pane and gate policy. If you opened a second conversation in the same session, check completed work before running `pao agent restart research`. This archives the active transcripts and starts a fresh conversation. |
| Startup times out | Attach to the pane. Check the gate policy, model access and service PATH. Restart after a profile change. |
| The agent runs but cannot edit | Check the workspace option, real path, effective mode, model support for `apply_patch` and pao rules. |
| The UI shows **stale link** after a daemon restart | Try a harmless granted tool. If it still fails, inspect the pane before restarting the agent. A restart starts a new conversation. Check completed actions before retrying. |

Pao can deliver the first message before Codex creates a transcript.
Once transcripts appear, pao needs one identifiable primary conversation
in the agent's working directory. Native child threads can coexist with
it. An incomplete transcript header can temporarily prevent delivery.
Let Codex finish writing it before retrying. Avoid switching conversations
inside the agent’s pane.

See [compatibility and troubleshooting](multi-runtime.md#compatibility-and-troubleshooting)
for more details.

## Native memory

Codex native memory is not supported. A Codex profile whose startup
command sets `--enable memories` is refused, and so is a Codex agent
started with, or given, a tag whose mount is a [memory folder](permissions.md#a-memory-folder).
Use an explicit project file, or a writable tag mount, for anything an
agent must hand on. An [explicit save](../adr/0134-explicit-native-memory-handoff.md)
is only a proposal.

## Read-only reviewers

Run reviewers only as trusted workers. A shared login gives the CLI write access to the service login
directory, including its settings and history. Read-only here describes
the Codex workspace permission. PAO tools still follow the grants on
the agent and its tags. Review those grants before enabling a watcher.

Save this as `profiles/codex-personal.yaml`. Substitute your account
and repository. Keep the checkout in a subdirectory so PAO owns the
top level. The profile is only a provider, a model and an account; the
read-only reviewer is a tag and a skill.

```yaml
# profiles/codex-personal.yaml
account: personal
share_login: true
backend: codex
inherit: [instructions, mcp, skills, settings]
tools:
  disable: []
instructions: AGENTS.md
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
workdir:
  git:
    url: https://github.com/yaad-index/personal-agent-orchestrator.git
    dir: repo
```

```yaml
# pao.yaml
tags:
  review:
    sandbox: read-only   # adds --sandbox read-only --enable shell_tool
    skills: [review]     # the reviewer's instructions
```

Run `pao config check pao.yaml` and try `pao spawn codex-personal --tag review --checkout pull/123/head`
with an existing PR number. For a watcher, use an operator-owned task with
profile `codex-personal` and the `review` tag. The launch also carries a tag
named `codex-personal`, which a task can ask for to select this model. The
dispatcher checks the account
budget. The effective user must match the account's `login_owner` and the
account must pin a `workspace_id`. Agent-initiated spawns, harvest seeds
and native memory are unsupported for Codex. The read-only shell runs offline.
Use ask mode for the first run and review the permission rules before
granting unattended actions.

For source edits, append `--sandbox workspace-write` to the profile's
startup command. This enables patches without enabling the shell. To
allow commands too, append `--enable shell_tool` or set
`sandbox: workspace-write` on a tag. A tag's sandbox replaces the
profile's setting. Both modes retain confinement and the same shared
login.

The node requires Linux confinement, a local MCP endpoint and a managed
hook policy inside the session. PAO covers project settings and skills
at the workdir root and checks the mounted policy before delivery and
adoption. A host policy that prevents the mount stops the launch. Keep
the service account and workdir ancestors under operator control.

End the reviewer with the normal kill action. Its private transcript
and login link are removed along with its session. The shared
login remains. End reviewers before changing their account or workspace.
If adoption fails, inspect the pane and stop it before reusing its name.
PAO retries private-state cleanup on restart or before reusing a name.
If it still fails, check the agent's owner record under
`~/.pao.codex/launch-*` before removing any stale state. Never remove the
service login as part of reviewer cleanup.
