# Running pao as a service

pao runs each agent in a session of its own tmux server. When pao starts, it takes back every configured agent whose session is still running, so an agent keeps its conversation across a pao restart ([ADR-0051](../adr/0051-agents-outlive-a-pao-restart.md)). That only works if stopping pao doesn't stop the tmux server with it.

pao starts the tmux server itself the first time an agent comes up, so the server is pao's child. A service manager that stops a service's whole process group takes the server down too, and every agent with it.

## Storage for confined agents

A confined session sees a fresh private directory at the service user's
usual `$HOME` path. Its storage comes from `state_dir/egress/<agent>/home`.
Keep `state_dir` on a filesystem with room for builds. A daemon restart
keeps the home of a surviving session. Ending the session removes this
directory. Store lasting output in the workdir or a mounted folder.

For configured agents, PAO keeps `~/.cache` and `~/go` under
`state_dir/agent-caches`, keyed by owner and agent name. A workdir or
explicit mount overlapping either path takes priority. Temporary agents
and task one-offs get fresh caches with each session. The usual backend
and SSH mounts still apply. The service user's other files stay hidden.

The persistent directories can grow. Stop the affected agents before
clearing them. Check for installed tools and other files under `~/go`
before deleting anything.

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

To end every agent as well, stop the agents first (`pao agent stop <name>`, or `pao kill` for a temporary agent, which harvests), or kill the tmux server yourself: `tmux -L <tmux_socket> kill-server`.

## What a restart keeps and what it doesn't

- **Configured agents** are taken back as they are. Their token for calling pao is kept in the state directory, readable by the node user alone.
- What an agent writes while pao is down is in its own context, but is not shown to anyone: pao follows its transcript from where it stands when pao starts again. A reply finished during a restart doesn't reach the chat. Ask again, or read the agent's terminal.
- **Temporary agents**, task one-offs included, are taken back too, as configured agents are (ADR-0093). pao keeps a record of each one while it exists, in the state directory, readable by the node user alone. An agent taken back keeps its name, tags, channel, the channel it answers on, and its launcher's reach, and ends only by its kill. A task one-off behind the egress plane loses its proxy, its injected credential and its run's secrets with the old process, so it reaches nothing outside until its task ends.
- **Sessions pao could not take back** keep running but take no messages: a session pao has no record of, such as a temporary agent started by a pao from before these records, or one of a configured agent that could not be verified as its current session (its profile may have changed since it began). pao never leaves one unmanaged: it tells the operator which it found, and lists each under "Left by a restart" on the Agents page, marked with why, until it is ended. pao never ends one by itself. A configured agent's old session blocks no start with a message the UI cannot act on: end it there, then start the agent with its current profile.
  - **A temporary agent's session** is ended with `pao kill <name>`, the **End and harvest** button under "Left by a restart" on the Agents page, or `/pao kill <name>` in chat: pao stops its session, keeps what is in its working directory as a harvest (the operator's to read, since pao has no record of its tags), and removes the directory. **End without collect**, `pao kill --no-collect <name>` or `/pao kill <name> --no-collect`, ends it the same way but keeps nothing: the directory is removed with no harvest (ADR-0092).
  - **A configured agent's session** is ended with the **End** button on the Agents page, or `pao kill --no-collect <name>` (`/pao kill <name> --no-collect` in chat). pao stops the session and nothing more: the agent stays registered and stopped, and its working directory stays in place, untouched and not harvested, as the directory the old session worked in cannot be established once the profile has changed. Without `--no-collect`, `pao kill <name>` refuses and says so. An agent that may kill it can end it this way too, through the agent tool's `end_only` option; the same option is refused for a temporary agent.

  Until then its name can't be started again, and pao says how to end it.
- **A temporary agent you launched that was stopped**, or whose session ended while pao was down, is taken back stopped from its record, with its working directory as it was: nothing is harvested or removed, and it starts again at its next message or `pao agent start` (ADR-0121).
- A task one-off's working directory whose session has ended, while pao was down or since, is harvested and removed when pao next starts, or when its name is started again. A recorded agent's harvest carries its profile and tags, as its kill's would. A directory is removed only after a complete harvest; otherwise it is kept and pao says where.
- When you reuse a name, pao checks the new agent’s profile, account and tags before reclaiming a previous working directory, cloning a repository or restoring a harvest. If that first check fails, the previous directory stays in place. If the check fails after provisioning, pao removes the new directory.
- A pending approval question is gone. The agent's tool call was refused when pao stopped, and the agent may ask again.
- An agent's link to pao's tools is not kept. Its MCP session lived only in the old pao process, so the new one answers a call on it with "session not found" (404), though the agent's token still works. A harness that does not open a new session, as Claude Code doesn't mid-conversation, has none of pao's tools (`report_task` among them) until it is restarted. pao says which agents it took back, and marks each one stale on the Agents page, in the node's agent JSON and in `pao agents --all`, until pao starts it again (`pao agent restart <name>`) or it reaches pao on a new session. The mark is apart from a temporary agent's idle or unused flag. After a 404 the harness must initialize a new MCP session using the same token. pao cannot reopen it on the harness's behalf ([ADR-0141](../adr/0141-mcp-sessions-after-restart.md)). If the harness stays disconnected, use **Restart with resume** when available to reconnect without losing the conversation. Otherwise, save any work you need from the conversation before running `pao agent restart <name>`. For configuration changes, use `pao reload` to keep the connection open.
- A restart of the tmux server, or of the host, still ends every agent.

## Reloading the configuration

`pao reload`, or `SIGHUP` to pao (`systemctl reload` with `ExecReload=/bin/kill -HUP $MAINPID` in the unit), reads the configuration again and puts it in effect without restarting pao ([ADR-0120](../adr/0120-pao-reloads-its-configuration-in-place.md)). The listening socket, the MCP sessions and the running agents are untouched.

- A reload is all or nothing. The file is checked whole, as `pao config check` does; if it does not load, nothing changes and the reason is given.
- Some settings are taken only by a restart: what pao is built around, such as `listen`, `state_dir`, `tmux_socket` and the providers. A reload that changes one is refused whole, and the refusal names each of them.
- What pao reads at each call, such as an agent's tags, a tag's tools and the gate's settings, applies from the next call. What an agent is started with, such as its tools, its mounts and its memory folder, applies at its next start.
- pao tells the operator what a reload changed. A reload that changes nothing says so, and tells no one.
- Changes to an agent's file are taken into the configuration but not into the running agent's definition until pao restarts.
- On the [configuration folder](getting-started.md#the-configuration-folder), a hand edit of `people/<name>/` or `access.yaml` is read by the same reload, and a file that does not load is named in the refusal while the last good configuration stays in effect. pao's own writes to those files go through one store that checks the whole folder before writing, and a write to a restart-only setting (`accounts:` in `pao.yaml`) says "written, takes effect at next restart". The node's own `bindings:` stay restart-only.
- A reload that changes the channels is refused for now: the channel layer is set up when pao starts, so a channel change needs a restart.

## Attaching to an agent's terminal

`pao attach <agent>` puts your terminal on the agent's own, on this node, without needing to know pao's tmux socket or session names. Detach with tmux's detach key (`C-b d` by default) and the agent keeps running. `--read-only` (`-r`) shows the terminal without letting you type into it. It needs the same access as starting or stopping the agent, works for configured and temporary agents alike, and must run as the node's own user, since that user's tmux server holds the sessions.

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

If the folder holding `pao.yaml` is a git working tree (clone the repository you maintain there), `pao config sync pao.yaml` fetches it, checks the new tip as `pao config check` would in a scratch checkout, fast-forwards the folder and asks the node to reload. A tip that does not validate is reported and the folder stays as it was. Sync refuses a folder with uncommitted tracked changes (commit pao's own writes first) and one that cannot fast-forward. A branch only ahead of the remote, holding commits made in the folder such as an agent's change whose push failed, is validated and pushed first, and a local branch the remote does not have yet is validated and published there; sync says so. Sync asks the remote for that branch by name, so a clone whose fetch refspec covers only one branch still sees it. Deleting the branch on the remote is undone by the next sync unless the folder's local branch is removed too. Without `--remote`, sync uses the branch's configured remote, else `origin`, the same remote an agent's change is pushed to, and the branch the local one tracks there. Sync waits while an agent's change is being written and committed. A branch that has diverged from the remote is refused, as before. An agent's change through the node tools is committed and pushed for it ([tags](tags.md#tags-that-manage-the-node)). Files git does not track are not in the checked copy, so the configuration must validate without them. `--no-reload` moves the folder only.

The Node page of the [management UI](ui.md) has the same sync as **Sync configuration**, shown only when the folder is a git working tree. It runs the same code as `pao config sync pao.yaml` with neither `--remote` nor `--branch`, takes the same lock, keeps every refusal (uncommitted tracked changes, a diverged branch, a tip that does not validate, a folder pinned by a rollback, which returns to a branch only with `pao config sync --branch`), and reloads the node when the folder moved. It reports the commit the folder moved from and to, or that it was already up to date, or why it was refused, with the validation error. A refusal can come after the folder's own commits were pushed, so the reason it gives is what to go by. When the page loses the node's answer, the node still finishes the sync, so the page says the outcome is unknown: check the folder and its remote before syncing again. When the synced commit changes a setting only a restart takes, such as `accounts` or `budget`, the node does not reload and keeps its last configuration; the result names the setting and offers **Restart pao**.

`pao config rollback <ref> pao.yaml` moves the folder to an older commit, tag or branch the same way and prints the commit it left. The folder is then detached at that commit; `pao config sync --branch main pao.yaml` returns to the branch. Rolling back automatically after a failed validation is not built.

## Restart an agent

**Restart** (`pao agent restart <name>`) starts a fresh conversation and applies
saved profile changes. **Restart with resume** (`pao agent restart --resume <name>`)
reopens the conversation with the running profile, home, tags and mounts.
Saved edits stay pending until a normal stop or fresh restart.

Once the agent is ready, pao posts one line in each attached chat.

- With resume, `[pao] Agent restarted. The conversation continues.`
- With a fresh session, `[pao] Agent restarted with a fresh session. Earlier conversation is not carried over.`

If the restart applied mount changes, the same line lists the affected paths
inside the agent's home, for example
`Mounts updated: added work, removed archive, changed mode of data.`
A failed restart or an agent without an attached chat sends no line.

Both choices apply to configured and temporary agents wherever Restart is
available. A resumed temporary agent keeps its name, transcript follower and
any task it holds. Task-launched one-offs still have End only.

The Agents page, profile editor and `pao agents --all` offer resume when the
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
  agents:
    writer: false
```

This enables automatic resume for configured agents except `writer`.
To opt in just one agent, set `enabled: false` and give that agent
`true` under `agents`. Temporary agents are excluded.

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
conversation. Use a manual fresh restart to apply pending profile edits.
