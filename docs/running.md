# Running pao as a service

pao runs each agent in a session of its own tmux server. When pao starts, it takes back every agent whose session is still running, so an agent keeps its conversation across a pao restart ([ADR-0051](../adr/0051-agents-outlive-a-pao-restart.md)). That only works if stopping pao doesn't stop the tmux server with it.

pao starts the tmux server itself the first time an agent comes up, so the server is pao's child. A service manager that stops a service's whole process group takes the server down too, and every agent with it.

## Storage for confined agents

A confined session sees a fresh private directory at the service user's
usual `$HOME` path. Its storage comes from `state_dir/egress/<agent>/home`.
Keep `state_dir` on a filesystem with room for builds. A daemon restart
keeps the home of a surviving session. Ending the session removes this
directory. Store lasting output in the workdir or a mounted folder.

Every agent gets fresh caches (`~/.cache`, `~/go`) with each session.
The usual backend and SSH mounts still apply. The service user's other
files stay hidden. Anything an agent should keep across sessions comes in
through a tag's mount.

## Temp folders

Each agent pao spawns gets a temp folder of its own at `state_dir/agent-tmp/<agent>`, beside its workdir (`state_dir/temp/<agent>`) and not inside it, and its `TMPDIR` points there. Claude Code's per-session folders (`claude-<uid>/`, `cc-socks/`), Codex's `TMPDIR` files, and the build and test output of the tools an agent runs all land there, not in the host's temp folder. A harvest never takes it. pao removes it when the agent ends, after the harvest, whether or not the workdir is kept. After a restart, the pass that reclaims left workdirs also removes every temp folder whose agent the node no longer holds and whose session no longer runs.

Programs put Unix sockets under `TMPDIR` too (Claude Code's go in `cc-socks/`), and a socket's path can be at most about 108 bytes. This holds for every agent, confined or not: keep `state_dir` short enough that `state_dir/agent-tmp/<agent>/cc-socks/` plus a socket name fits.

A Codex agent whose shell may edit files may also write its temp folder, so the commands it runs can use `TMPDIR`. A read-only shell stays read-only there too.

A confined agent with a temp folder also sees that folder as `/tmp`, so programs that ignore `TMPDIR` and write to `/tmp` directly write into it too. Codex's `codex-daemon-<uid>` and `codex-bwrap-synthetic-mount-targets-<uid>` are two such folders. Its `TMPDIR` stays the folder's own path, which it also keeps in view, so what names the folder by that path (the Codex shell's write grant above among it) still reaches it. The folder is mode 0700, so this `/tmp` is not the world-writable, sticky `/tmp` of a host: only the agent's user can use it. Where the host has a `/dev/shm`, the agent's is a private tmpfs capped at 1 GiB, which goes away with the session. Nothing of the host's `/tmp` or `/dev/shm` shows inside, so a program installed under the host's `/tmp` can't be run from such an agent. What pao keeps in view for the agent stays reachable at its own path even when it sits under the host's `/tmp`: its workdir, its sockets, its proxy and its temp folder. When one of those sits under the host's `/tmp`, the empty folder or file it is mounted on is made inside the temp folder and stays there until pao removes the temp folder.

A confined agent with no temp folder, and an agent running outside the sandbox, share the host's `/tmp` and `/dev/shm`; outside the sandbox only `TMPDIR` moves. Programs that write to `/tmp` directly, such as Codex, still write there on the host.

## Upgrading from a mesh

Each installation now runs independently. Before restarting, remove `mesh_file`, `mesh_listen` and `mesh_key` from each configuration and run `pao config check /path/to/pao.yaml`. The loader rejects these keys. Retire the old listener and update any scripts using `pao mesh`, `--on` or node-qualified IDs. Run commands against the instance that owns the agent and use the IDs it returns. Check that each instance has its own channels and avoid polling the same bot from two instances.

## systemd

With systemd, set `KillMode=process` in pao's unit. Stopping or restarting the service then ends only pao itself, and the tmux server keeps running:

```ini
[Service]
ExecStart=/path/to/pao run /path/to/pao.yaml
Restart=on-failure
KillMode=process
```

systemd logs that it found a left-over process when the service starts again. That process is the tmux server, kept on purpose.

A node that [updates itself](self-update.md) stays the service's main process: after its first update it supervises the build that serves, and `Restart=on-failure` starts it again if no build would start.

To end every agent as well, stop the agents first (`pao agent stop <name>`, or `pao kill <name>`, which harvests), or kill the tmux server yourself: `tmux -L <tmux_socket> kill-server`.

## What a restart keeps and what it doesn't

- **Every agent** is taken back, task one-offs included (ADR-0093, ADR-0146). pao keeps a record of each one while it exists, in the state directory (`temps.json`), readable by the node user alone, with its token for calling pao. An agent taken back keeps its name, tags, mode, channel, the channel it answers on, and its launcher's reach, and ends only by its kill. A task one-off behind the egress plane loses its proxy, its injected credential and its run's secrets with the old process, so it reaches nothing outside until its task ends.
- What an agent writes while pao is down is in its own context, but is not shown to anyone: pao follows its transcript from where it stands when pao starts again. A reply finished during a restart doesn't reach the chat. Ask again, or read the agent's terminal.
- **An agent whose session ended**, stopped or ended while pao was down, is taken back stopped from its record, with its working directory as it was: nothing is harvested or removed, and it starts again at its next message or `pao agent start` (ADR-0121).
- **Sessions pao could not take back** keep running but take no messages: a session pao has no record of, such as one started by a pao from before these records. pao never leaves one unmanaged: it tells the operator which it found, and lists each under "Left by a restart" on the Agents page, marked with why, until it is ended. pao never ends one by itself. End it with `pao kill <name>`, the **End and harvest** button under "Left by a restart" on the Agents page, or `/pao kill <name>` in chat: pao stops its session, keeps what is in its working directory as a harvest (the operator's to read, since pao has no record of its tags), and removes the directory. **End without collect**, `pao kill --no-collect <name>` or `/pao kill <name> --no-collect`, ends it the same way but keeps nothing: the directory is removed with no harvest (ADR-0092). Until then its name can't be started again, and pao says how to end it.
- **Kept working directories** lists directories left after a harvest or removal failure. See [Agents](agents.md#agents-in-the-ui) for retry options.
- A task one-off's working directory whose session has ended, while pao was down or since, is harvested and removed when pao next starts, or when its name is started again. A recorded agent's harvest carries its profile and tags, as its kill's would. A directory is removed only after a complete harvest; otherwise it is kept and pao says where.
- When you reuse a name, pao checks the new agent’s profile, account and tags before reclaiming a previous working directory, cloning a repository or restoring a harvest. If that first check fails, the previous directory stays in place. If the check fails after provisioning, pao removes the new directory.
- A pending approval question is gone. The agent's tool call was refused when pao stopped, and the agent may ask again.
- An agent's link to pao's tools is not kept. Its MCP session lived only in the old pao process, so the new one answers a call on it with "session not found" (404), though the agent's token still works. A harness that does not open a new session, as Claude Code doesn't mid-conversation, has none of pao's tools (`report_task` among them) until it is restarted. pao says which agents it took back, and marks each one stale on the Agents page, in the node's agent JSON and in `pao agents`, until pao starts it again (`pao agent restart <name>`) or it reaches pao on a new session. The mark is apart from an agent's idle or unused flag. After a 404 the harness must initialize a new MCP session using the same token. pao cannot reopen it on the harness's behalf ([ADR-0141](../adr/0141-mcp-sessions-after-restart.md)). If the harness stays disconnected, use **Restart with resume** when available to reconnect without losing the conversation. Otherwise, save any work you need from the conversation before running `pao agent restart <name>`. For configuration changes, use `pao reload` to keep the connection open.
- A restart of the tmux server, or of the host, still ends every agent.

## Check the whole configuration

Run `pao config check /path/to/pao.yaml` before restarting. Give it the
node file once, even if you keep profiles or skills outside that folder.
It reads the configuration without starting a node or writing state. A
nonzero exit reports independent failures together. Fix decoding errors
first. A missing or unreadable definition can also cause an unknown
reference, and a broken node file can hide paths specified only there.
Run the check again after repairs. Success prints the node name and any
advisory notes.

The table describes the executable schema in `internal/config.Schema`.
It uses the same typed YAML definitions, defaults and adapter checks as
the node. Relative node paths start at the directory containing the file
you passed.

| Source | What pao checks |
| --- | --- |
| Node file | Node settings, hosts, accounts and logins, secrets, tags and mounts, tools and upstreams, policy, task settings, providers and adapter options, channels, groups and topics |
| `profiles_dir/*.yaml` | Every [profile](agents.md), including unused ones, its backend, trial launch, account and secret injection |
| `skills/index.yaml` or the explicit `skills` directory's index | The [skill entries](tags.md), their files and folders and the skills named by tags |
| `triggers/*.yaml` | Each template's name, signal, task or notification, profile and tags |
| `people/<name>/index.yaml` | Identity, handles, tags and base channel. An explicit check also reads each personal skills index at its configured absolute path. An unavailable personal source does not block reload or sync. |
| `people/<name>/channels.yaml` | Channel ownership, targets and names across the node |
| `people/<name>/routes.yaml` and `trusted.yaml` | Routing restrictions and remembered allows |
| `access.yaml` | Access grants when the people layout is active |
| `managed.yaml` or the configured managed path | Legacy managed configuration, only without `people/` and with management enabled |

The check follows the active layout. It skips unrelated YAML, runtime
state and the old managed file after migration to `people/`. Old agent
files are an error. A validator can stop within a malformed definition
while the check continues through the other files.

## Reloading the configuration

`pao reload`, or `SIGHUP` to pao (`systemctl reload` with `ExecReload=/bin/kill -HUP $MAINPID` in the unit), reads the configuration again and puts it in effect without restarting pao ([ADR-0120](../adr/0120-pao-reloads-its-configuration-in-place.md)). The listening socket, the MCP sessions and the running agents are untouched.

- A reload is all or nothing. The file is checked whole, as `pao config check` does; if it does not load, nothing changes and the reason is given.
- Some settings are taken only by a restart: what pao is built around, such as `listen`, `state_dir`, `tmux_socket` and the providers. A reload that changes one is refused whole, and the refusal names each of them.
- What pao reads at each call, such as an agent's tags, a tag's tools and the gate's settings, applies from the next call. What an agent is started with, such as its tools, its mounts and its memory folder, applies at its next start.
- pao tells the operator what a reload changed. A reload that changes nothing says so, and tells no one.
- Changes to a profile apply to agents started from it afterwards; an agent already running keeps what it was started with.
- On the [configuration folder](getting-started.md#the-configuration-folder), a hand edit of `people/<name>/` or `access.yaml` is read by the same reload, and a file that does not load is named in the refusal while the last good configuration stays in effect. pao's own writes to those files go through one store that checks the whole folder before writing, and a write to a restart-only setting (`accounts:` in `pao.yaml`) says "written, takes effect at next restart". A `bindings:` list in `pao.yaml` is refused: standing bindings are set on a running agent ([agents.md](agents.md#moving-from-agent-files)).
- A reload that changes the channels is refused for now: the channel layer is set up when pao starts, so a channel change needs a restart.

## Attaching to an agent's terminal

`pao attach <agent>` puts your terminal on the agent's own, on this node, without needing to know pao's tmux socket or session names. Detach with tmux's detach key (`C-b d` by default) and the agent keeps running. `--read-only` (`-r`) shows the terminal without letting you type into it. It needs the same access as starting or stopping the agent, works for every agent, and must run as the node's own user, since that user's tmux server holds the sessions.

When another window or pane has focus, `pao attach` selects the original
agent pane. Other clients on the same tmux session may see that focus
change, even when you attach read-only. An older daemon that returns
only a session name opens the current window.

You can change focus or open another window while attached. PAO keeps
sending messages and startup keys to the pane it launched, even after
the daemon restarts. It records the window, pane and process IDs in the
tmux session option `@pao-pane`. Leave this option in place.

If you close, move or respawn the agent pane, PAO can lose track of
the original process and refuse attachment or delivery. Inspect the session before
restarting the agent. Restarting ends every pane in that session.
For sessions started before PAO recorded pane IDs, keep just the agent
pane open across all windows so PAO can identify it.

> **This is an operator's debugging tool.** Typing into the pane is acting as the agent's terminal user: what you type reaches the agent the way a person at its keyboard would, not as a chat message or `pao message`, so it carries no sender and goes around their attribution. The gate still decides every tool call the agent then makes, since its hook runs whoever wrote the prompt. Use `--read-only` to look without that risk.

## A configuration folder in git

If the folder holding `pao.yaml` is a git working tree (clone the repository you maintain there), `pao config sync pao.yaml` fetches it, checks the new tip as `pao config check` would in a scratch checkout, fast-forwards the folder and asks the node to reload. A tip that does not validate is reported and the folder stays as it was. Sync refuses a folder with uncommitted tracked changes you made by hand; changes pao made on its own are committed first (see below). A branch only ahead of the remote, holding commits made in the folder such as an agent's change whose push failed, is validated and pushed first, and a local branch the remote does not have yet is validated and published there; sync says so. Sync asks the remote for that branch by name, so a clone whose fetch refspec covers only one branch still sees it. Deleting the branch on the remote is undone by the next sync unless the folder's local branch is removed too. Without `--remote`, sync uses the branch's configured remote, else `origin`, the same remote an agent's change is pushed to, and the branch the local one tracks there. Sync waits while an agent's change, or one of pao's own, is being written and committed. When the folder has commits the remote lacks and the remote has new commits too (a push that lost a race), sync replays the folder's commits on top of the remote's tip in a scratch checkout, checks the result as `pao config check` would, pushes it, moves the folder to it and reloads; it says it replayed them. A real conflict (the same lines changed on both sides) is refused, naming the conflicting files; so are local commits that include a merge (replaying would drop the merge), a result that does not validate and a push that fails, and the folder, its branch and the remote are then left exactly as they were, for you to reconcile. If the folder's branch moves while sync runs (a commit made in it by hand), or its checkout does (a switch to another branch or a detach), sync refuses rather than pushing from or moving it, and leaves that commit or checkout in place. An agent's change through the node tools is committed and pushed for it ([tags](tags.md#tags-that-manage-the-node)).

pao commits its own writes too. When pao rewrites `managed.yaml` on its own (a channel's default agent dropped as an agent is removed, a takeover, a stream or binding, a channel changed in the management UI), the change is committed as its own commit, with a subject naming what changed such as `pao: routes.assignments v43: default for team dropped (was alice)`, and pushed the way an agent's change is, with the working tree's branch, remote and identity. A failed push is pushed by the next sync. If the commit itself fails, the write stays, pao tells you once with the file and the reason, and the next sync commits it, provided the file still holds exactly what pao wrote: pao records that content in the working tree's git directory before writing. When pao could not record it (git could not be read, the folder stayed busy, the record could not be saved), or the folder is pinned to a commit by a rollback, the notice says so: no sync commits that write, so commit or revert it by hand, as sync refuses the folder until then. When you have staged a version of `managed.yaml` that pao did not write, pao does not commit over it, and the notice says so: unstage it (`git restore --staged managed.yaml`) and the next sync commits pao's write, or commit by hand; sync refuses the folder until then. (Unstaging a new `managed.yaml` that is not in the repository yet leaves it untracked, and so yours, as below.) A `managed.yaml` you keep untracked is written but never committed, so it stays out of the repository: one that was there before pao wrote it, one you staged that is not committed yet and then unstaged, and one whose removal from the repository you committed, even when it still holds what pao wrote. Only a new `managed.yaml` pao created itself, whose commit failed before it was staged, is committed by the next sync, while it holds what pao wrote and no commit has touched it since. When `managed.yaml` holds a change you made by hand and have not committed (unstaged, or the file removed), pao's write, which keeps that change, is written but neither committed nor left for a sync to commit, and the notice says so: commit it by hand (with your change, if it is meant to stay) or revert it; sync refuses the folder until then. Before writing, pao also reads `managed.yaml` again under the folder's lock: when a sync changed it after pao read it, a channel change from the management UI is made again to the synced version instead of writing the old one back. A route change (an assignment, stream or binding) is made only while its section of `managed.yaml` still holds what pao read at start or last wrote there: when a sync or a hand edit changed that section, the change is refused and the file left as it is, since pao keeps the routes it started with; start pao again to take the new routes, then make the change again. An edit you make by hand, even to `managed.yaml`, is never committed for you, and sync refuses it as before. Files git does not track are not in the checked copy, so the configuration must validate without them. `--no-reload` moves the folder only.

Sync and rollback initialize and update every Git submodule recursively to the commits recorded by its parent, including a [skills source](tags.md) kept at `skills/`. Git needs access to those repositories both in the scratch checkout before validation and in the live folder before reload.

If you omit `skills:`, pao uses any existing `skills/` directory beside `pao.yaml`. Even if no tag names a skill, a missing or invalid `index.yaml` there blocks `pao config check`, reload and sync. Startup logs a warning and continues.

The Node page of the [management UI](ui.md) has the same sync as **Sync configuration**, shown only when the folder is a git working tree. It runs the same code as `pao config sync pao.yaml` with neither `--remote` nor `--branch`, takes the same lock, keeps every refusal (uncommitted tracked changes pao did not make, a diverged branch whose changes conflict, a tip that does not validate, a folder pinned by a rollback, which returns to a branch only with `pao config sync --branch`), and reloads the node when the folder moved. It reports the commit the folder moved from and to, or that it was already up to date, or why it was refused, with the validation error. A refusal can come after the folder's own commits were pushed, so the reason it gives is what to go by. When the page loses the node's answer, the node still finishes the sync, so the page says the outcome is unknown: check the folder and its remote before syncing again. When the synced commit changes a setting only a restart takes, such as `accounts` or `budget`, the node does not reload and keeps its last configuration; the result names the setting and offers **Restart pao**.

`pao config rollback <ref> pao.yaml` moves the folder to an older commit, tag or branch the same way and prints the commit it left. The folder is then detached at that commit; `pao config sync --branch main pao.yaml` returns to the branch. Rolling back automatically after a failed validation is not built.

## Restart an agent

**Restart** (`pao agent restart <name>`) starts a fresh conversation, with
what the agent carries now. **Restart with resume** (`pao agent restart --resume <name>`)
reopens the conversation with the running profile, home, tags and mounts.

Once the agent is ready, pao posts one line in each attached chat.

- With resume, `(pao): Agent restarted. The conversation continues.`
- With a fresh session, `(pao): Agent restarted with a fresh session. Earlier conversation is not carried over.`

If the restart applied mount changes, the same line lists the affected paths
inside the agent's home, for example
`Mounts updated: added work, removed archive, changed mode of data.`
A failed restart or an agent without an attached chat sends no line.

Both choices apply to every agent but a task's one-off, which has End
only. A resumed agent keeps its name, transcript follower and any task it
holds.

The Agents page and `pao agents` offer resume when the
running agent's harness can reopen its recorded conversation. The operator
API reports `can_resume` in
`GET /v1/node` and accepts `POST /v1/agents/{name}/resume`. If the transcript is
missing or no longer matches, the check refuses to stop the agent. A resume
never retries as a fresh launch.

## Automatically resume stale agents

By default, you decide when to restart an agent. To let pao reconnect
stale agents after a daemon restart, add this top-level setting to the
node configuration and run `pao reload`.

```yaml
auto_restart:
  enabled: true
  profiles:
    claude-writer: false
```

This enables automatic resume for every agent except those started from
the profile `claude-writer`. `profiles` is keyed by the profile an agent
was started from. To opt in just one profile's agents, set
`enabled: false` and give that profile `true` under `profiles`. A task's
one-off is never resumed: it has no restart. `auto_restart.agents`, the
old switch by agent name, is refused at load with a pointer to
`auto_restart.profiles`.

Every ten seconds pao checks for a safe point. The agent must have no
assigned, running, blocked or parked task, active call, command,
compaction or unanswered question. Its harness must be at the input
prompt with the last turn complete and no outstanding input. pao holds
new deliveries and task assignments through the resume. Avoid typing
directly into an attached session while automatic resume is enabled.

If the adapter cannot resume the recorded conversation or pao cannot
confirm a safe point, the agent stays stale. pao sends one waiting
notice after a minute of deferrals. You can inspect the session and use
**Restart with resume**
when available. A successful automatic restart is logged and announced
with the agent name and reason. It preserves the running profile and
conversation. Use a manual fresh restart for a new conversation.
