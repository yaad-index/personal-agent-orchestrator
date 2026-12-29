# Set up a Codex agent with a ChatGPT subscription

Add a configured agent called `research` to an existing Linux pao node.
It can edit files and run tests in one trusted project. You can chat with
it, schedule work for it and attach to its terminal. Claude Code is optional.
For a Claude Code agent, see [Set up a Claude Code agent](claude-code.md).

This guide uses native ChatGPT login without an API key. Automatic
directory assignment requires a build with the optional working directory
field. For older builds that require both paths, use the
[explicit paths](multi-runtime.md#explicit-paths-for-older-builds).
Configured agents use the interactive Codex terminal. For a disposable reviewer, see [read-only profiles](#read-only-launch-profiles).
[Compare workflows with Claude Code](multi-runtime.md#compare-workflows).
For separately billed API use, see [the API template](multi-runtime.md#use-an-api-key).

## 1. Check the node and choose a project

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

The example assumes the pao owner is `alice`. Leave the working directory
blank to let pao create the agent home on first launch. For an existing
project, mount it under that home with a tag. Start with an empty home
for this walkthrough. The example uses ask mode until step 6.
[Add the project mount](#7-mount-an-existing-project) after switching
to auto or skip.

If you specify a working directory yourself, create it first and use
its real absolute path. Review the project and parent directories.
Codex trusts the project and can load settings, instructions,
skills and MCP servers.
A build can execute code in the project, including changes just made
by the agent. Keep secrets out of the project.

## 2. Add the template

Save this as `profiles/codex.yaml` in the node's profiles directory.
If the name is taken, use a new filename and match its stem in step 3.

```yaml
# profiles/codex.yaml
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

Keep `-c forced_login_method=chatgpt` immediately after `codex`. A bare
`codex` startup command selects API billing in pao. The subscription
profile fails if its native login is unavailable.

- For edits without shell commands, remove `--enable shell_tool`.
- For the default read-only profile, remove both `--sandbox workspace-write`
  and `--enable shell_tool`.
- `disable: []` replaces node-wide tool exclusions, including the Claude
  defaults in the starter config. Review [Codex exclusions](multi-runtime.md#exclude-codex-tools)
  before clearing any restrictions your node requires.

## 3. Create the agent

For a private login without a pinned workspace or scheduling, leave
`account` unset. If you need a pinned workspace or
budget-gated scheduling, [configure a named account](multi-runtime.md#assign-named-chatgpt-accounts)
before first launch.

For a shared login, [configure the account](#share-your-native-login)
and set `account: personal` in the template before creating the agent.

Choose **one** of these paths.

- **UI.** Check the configuration and restart the [pao service](running.md)
  to load the template. Open **New agent**, select `codex`, enter
  `research` and leave **Working directory** blank. Review the owner
  and tags. If the account names you as its login owner, the draft
  offers `# share_login: true`. Leave it commented for a private login.
  Remove the leading `#` and space only if you trust this agent with
  write access to the service login, settings and history. Save the agent.
- **Files.** Save the following YAML as `agents/research.yaml`. Pao
  derives the transcript path from the assigned agent home.

```yaml
# agents/research.yaml
name: research
profile: codex
user: alice
tags: [alice]
mode: ask
```

Run `pao config check pao.yaml` before each service restart. Confirm
the agent appears in the configuration. If the operator lacks access,
grant it for this agent on the running node.

```sh
pao access grant operator --agent research
```

## 4. Choose the login

### Share your native login

For your own configured agents, including scheduled work, use one
file-backed ChatGPT login under the Linux service user's `$HOME/.codex`.
If you already use that login in a terminal, keep it. The adapter uses
this fixed location even if your interactive shell sets `CODEX_HOME`.

Before the first start, add this entry to the `accounts` list in
`pao.yaml`. Substitute your [workspace ID](multi-runtime.md#assign-named-chatgpt-accounts)
and PAO user. Choose the budget reader matching your plan.

```yaml
accounts:
  - name: personal
    login_owner: alice
    workspace_id: 11111111-1111-4111-8111-111111111111
    metered: true
    reader: codex-subscription
```

Set `account: personal` in the Codex template or each participating
agent file. The account selects a budget and workspace. To use the
service login, set both of these fields in the individual agent file
at setup, alongside its name, profile and tags.

```yaml
user: alice
share_login: true
```

Leave `share_login` out for agents with their own login, even on the
same account. Scheduled work uses the agent's selection. A failed
private sign-in stops startup without switching to the service login.
A shared agent cannot start with a different owner or an account
without `login_owner`.

Check the configuration and restart pao. Start each agent in its own
assigned home. If the login is missing, follow the printed command once
as the service user. Pao preserves
an existing private login and refuses to replace it with a link.

To withdraw access, remove `share_login` in the agent editor and save.
For a hand-edited file, restart pao so it reads the change. Remove agent
opt-ins before removing the account’s `login_owner`. Pao records the
authorized session labels in `shared-logins.json` in the node state
directory. It stops matching sessions and pauses work already assigned
to those agents before adoption. Only the operator can resume that work.
Unassigned tasks have no login yet and remain eligible for other agents
by tag. Pause the schedule too if you want to stop future firings.

Withdrawal leaves the operator’s login and other agents intact. Use a
fresh workdir for a private login. Pao refuses to treat the old link as
a private login. Keep the old history private.

**Only enable this for agents you trust with your account.** Each agent
has its own tmux session, settings and transcripts. Pao links its
`auth.json` to the service login. Codex needs the parent directory
writable to renew credentials, so the Codex process can access the service
user's entire `.codex` directory, including history. Logging out affects
all agents using it. Simultaneous renewal can interrupt a turn. Stop
affected agents, check their last edits and login status, and sign in
again if required before restarting. Pao does not retry edits or switch
to API billing. A monthly sign-in interval is still unverified.

### Use a private login

Omit `share_login` for separate sign-in per workdir. In either mode, run

```sh
pao agent start research
```

When a private login is missing, the first start prepares the directory and
stops with a login command. The **Agents** page also shows it under
**Sign-in help**. Run the exact command as the service user in a private
terminal. Keep any workspace option pao supplied.

When startup leaves the agent stopped with a login problem, pao sends
a private notice to the node operators, including for a start triggered
by scheduled work. The notice names the agent and points to **Sign-in
help**. It omits the login command and provider output. Repeated starts
during the same outage give one notice per agent until a launch succeeds
or the daemon restarts.

On the node, run `pao agent workdir research` or expand **Working directory**
on the agent card to find the project folder. Add the agent's role to
`AGENTS.md` there. If the project uses `AGENTS.override.md`, set
`instructions` to that filename instead. Keep `CODEX_HOME` from the
login command separate. It holds private Codex state.

Pao supplies the MCP connection automatically. In a confined auto or
skip session with an assigned home and an empty `.codex` directory,
the driver provides a read-only `.codex/config.toml` inside the session.
If the directory already contains files, pao preserves them and passes
the connection on the command line.

Complete the [device login](https://developers.openai.com/codex/auth/)
yourself and check that status reports ChatGPT. Keep the one-time code
private. For a browser on the same host, omit `--device-auth`.

Codex reuses this private login across restarts. It may require you to
sign in again. Keep the directory private (0700) and `auth.json` private
(0600). Processes running as the same Linux user can read credentials.
Never copy the login file between agents or paste it into chat.

## 5. Start and verify the agent

Run `pao agent start research` or choose **Start** on the Agents page.
The browser returns immediately and shows when a session is running
but waiting for readiness. If startup times out, inspect the session
with `pao attach research`. Choose **Check readiness** to retry with the
same session or **Stop** to end it.

For a confined agent, pao installs its generated `PreToolUse` gate as
the only hook source in the session's private mount namespace. No hook
review is needed. Pao checks the live policy against the expected command,
workspace permissions and timeout before delivery and on adoption.
It refuses to cover an existing `/etc/codex`. Restart older sessions to
apply the policy. Project and user hooks do not run in this mode.

For an explicitly unconfined agent, attach in a second terminal and
review the hook in Codex before accepting it. Detach with **Ctrl-b**
then **d**. Review changed hooks again on the next launch.

```sh
pao agents --all
pao chat --to research
```

Ask for a short reply first. Then try this in a disposable project where
`pao-check.txt` does not already exist.

> Create pao-check.txt containing only the word ready. Run
> `cat pao-check.txt` and report what it printed. Leave all other files alone.

Review any permission prompts. On the node, check that the file contains
`ready`. On pao 0.19.0, use your explicit working directory.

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

For an existing checkout, keep the assigned agent home and its login.
In this example, the agent works in `project/` under that home. The
files stay in `/srv/projects/app` on the host. Choose a trusted checkout
that the node user can read and write. Leave `project/` empty in the
agent home so the mount cannot hide existing files.

Finish any work and run `pao agent stop research`. Add this entry to
the node's `tags` map in `pao.yaml`, keeping any other entries.

```yaml
tags:
  app-rw:
    mounts:
      - {folder: /srv/projects/app, at: project, mode: rw}
```

In `agents/research.yaml`, keep the existing tags and add `app-rw`.
For the agent from step 3, use these values.

```yaml
tags: [alice, app-rw]
mode: auto
```

Run `pao config check pao.yaml`, restart the [service](running.md)
and start `research` again. Ask it to read a known file such as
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
| Startup times out | Attach to the pane. Check the gate policy, model access and service PATH. Restart after a template change. |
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

A writable memory tag automatically enables native memory for a confined,
configured agent. Assigning the tag also authorizes background model
requests. Without a memory tag, native memory is off by default.

For continuity, use a configured agent. Codex 0.179.0 skips the active
thread during extraction. A replacement with a fresh home can read a
previous summary but lacks the private database and rollouts needed to
extract the last conversation. Exiting the worker does not flush it.

PAO rejects memory tags on disposable Codex agents at launch and on live tag changes. Remove the memory designation from the requested tags
or use a configured agent. Do not share the private home. An
[explicit save](../adr/0134-explicit-native-memory-handoff.md) is only a
proposal.

To enable private memory, add `--enable memories` to its startup command
after the login and model options and before any sandbox options. For
example, use `codex -c forced_login_method=chatgpt --enable memories`
with a ChatGPT login. Restart the agent to apply the change. To turn it
off, remove the option and any memory tag and restart the agent.

With memory enabled, the agent has private memory by default, including
when a schedule sends it work. Sharing a ChatGPT login does not share
memory. Codex 0.179.0 reads an existing summary at startup and can
extract memories from older threads on a later launch after they have
been idle (six hours by default). Consolidation into a summary is separate.
Use an explicit project file for a handoff that must be available immediately.

To share native memory, give trusted, sandboxed agents a
[memory tag](permissions.md#a-memory-folder) such as `reviewer` and
restart them. Use a dedicated folder on the node.

```yaml
tags:
  reviewer:
    mounts:
      - {folder: /srv/reviewer, mode: rw, memory: notes}
```

Codex uses `reviewer/notes` through the existing mount. Run one writer
at a time. Each writer can replace summaries and raw notes. Treat the
whole folder as sensitive model input. Use only trusted writers and keep
links and special files out of the folder. Startup checks cannot prevent
changes by another process after launch.

While memory stays enabled in the same folder, earlier rollouts remain
in the live sessions directory across launches for extraction. They
retain conversation text on disk. Disabling memory archives the sessions
and database on the next launch and leaves private notes on disk.

Removing the tag restarts the agent, and the restarted agent no longer has the folder mounted. Memory
turns off unless `--enable memories` is set, in which case the agent
resumes using its private memory. A folder change archives the old sessions and
native SQLite state privately so the new folder will not receive earlier
turns through extraction. The login stays in the agent profile. Archives
take disk space and may contain sensitive text.

Memory processing can make additional model requests on the configured
provider. ChatGPT agents keep using their subscription. An explicitly
configured API agent can incur additional charges. The native note tool
stays disabled.

## Read-only launch profiles

Use a [shared native login](#share-your-native-login) only for trusted
workers. A shared login gives the CLI write access to the service login
directory, including its settings and history. Read-only here describes
the Codex workspace permission. PAO tools still follow the grants on
the agent and its tags. Review those grants before enabling a watcher.

Save this as `profiles/codex-personal.yaml`. Substitute your account,
repository and model. Keep the checkout in a subdirectory so PAO owns the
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
and native memory are unsupported. The read-only shell runs offline.
Use ask mode for the first run and review the permission rules before
granting unattended actions.

For source edits, append `--sandbox workspace-write` to the profile's
startup command. This enables patches without enabling the shell. To
allow commands too, append `--enable shell_tool` or set
`sandbox: workspace-write` on a tag. A tag's sandbox replaces the
profile's setting. Both modes retain confinement and the same shared
login requirements.

The node requires Linux confinement, a local MCP endpoint and a managed
hook policy inside the session. PAO covers project settings and skills
at the workdir root and checks the mounted policy before delivery and
adoption. A host policy that prevents the mount stops the launch. Keep
the service account and workdir ancestors under operator control.

End the reviewer with the normal kill action. Its private transcript
and login link are removed along with the temporary session. The shared
login remains. End reviewers before changing their account or workspace.
If adoption fails, inspect the pane and stop it before reusing its name.
PAO retries private-state cleanup on restart or before reusing a name.
If it still fails, check the agent's owner record under
`~/.pao.codex/launch-*` before removing any stale state. Never remove the
service login as part of reviewer cleanup.
