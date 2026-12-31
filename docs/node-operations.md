# Node operator tools

An agent carrying a node management tag can call `operate_node` on its own
node. Give one `operation`, a `name` for a named target and optionally a
`query` of string values and a JSON object in `body`. The table below names
the corresponding local API routes under `/v1/`. The agent cannot choose a
URL or method. The tool returns the response in `result`.

For example, to read a transcript, call

```json
{"operation":"watch","name":"worker","query":{"level":"2","entries":"20"}}
```

To change the least notice level shown in a person's chat, call

```json
{"operation":"chat_level","name":"person","body":{"level":"warn"}}
```

The action at the gate is `pao.node_admin.operate_<operation>` or
`pao.node_root.operate_<operation>`. Root covers changes to protected
settings, including operations that could replace them wholesale. A launch,
task creation or task edit supplying management tags also needs root.
A task or lifecycle action on an existing management target also requires root. The daemon checks the tags again after the gate answers. Ordinary launches use the caller’s spawn grants. Specifying a mode, owner, takeover or checkout requires root. Messages use the caller’s own routing permissions.

Accepting a task or trigger and relaying a decision or prompt choice require a live operator answer at the gate. A remembered allow cannot supply that answer.

Root actions and control-plane actions such as starting agents or accepting
tasks default to red. Other operations default to yellow. Each request shows
its target and inputs at the gate and records the agent and outcome. Never
pass credential values in these inputs.

## Operator coverage

Names without a tool prefix in this table are operations of `operate_node`.

| UI | CLI | Tools and operations |
|---|---|---|
| TriggerEdit, TriggerView | triggers list/show/remove/resume | `manage_node_triggers` including rename |
| TriggerEdit, TriggerView | triggers set/fire/accept/key | `set_operator_trigger`, `fire_trigger`, `manage_node_triggers` accept. Only the operator provisions call keys. [Trigger restrictions](tasks.md) apply. |
| Node | node-log, mounts | `read_node_log`, `list_mounts`, `clean_mounts` |
| Node, Updates | run, version, reload | node, updates, check_update, reload, config_rollback, `restart_node`, `update_node` |
| Profiles, LaunchProfiles, LaunchProfileView | agent, spawn | profiles, profile, launch_profiles, launch_profile, launch_failures, spawn, start, stop, resume, restart, `create_profile`, `edit_profile`, `remove_profile` |
| Tags | | tags, bundles, `read_tag`, `create_tag`, `edit_tag`, `remove_tag` |
| Access, Bindings | access, identity, channel, bindings | people, handles, grants, grant, revoke_grant, delete_person, chat_level, bindings, defaults, channels and related changes below. `create_person`, `edit_person`, `create_channel`, `edit_channel`, `remove_channel`, `set_routes`. |
| Agents, Watch, Conversations | chat, message, kill, collect, agents, stream, watch, attach, view | node, agents, message, kill, collect, stream, watch, session, view, channel_config, defaults, bindings |
| Harvests, HarvestView, Rejected | harvests, inbound | harvests, lineage, harvest, harvest_file, delete_harvest, rejected |
| Tasks, NewTask, TaskView | tasks | tasks, task, create_task, edit_task, priority and the task actions below |
| Advanced, Skills, Approvals, Login, Caveats | config, budget, upstream | config_check, config_sync, config_rollback, upgrade, migrate_profiles, migrate_workflows, budget, skills, questions, decide, remembered, remember, forget, rules, caveats, backends. `set_danger_group`, `remove_danger_group`, `set_gate_setting`, `set_node_setting`, `create_secret`, `edit_secret`, `remove_secret`, `check_secret`, `create_account`, `edit_account`, `remove_account`, `create_mcp_upstream`, `edit_mcp_upstream`, `remove_mcp_upstream`. Interactive login and upstream authorization require a human. |
| Diagnostics | hook, egress-exec, egress-connect, statusline | diagnose_hook, diagnose_egress, diagnose_statusline |

Secret values, including one-time identity invitation and channel claim
tokens, stay with the operator, as do the `hosts:`, `listen:` and
`mcp_bindable:` keys of `pao.yaml`, which no tool writes. A node-root agent
manages secret entries and checks a value with `check_secret`, which never
returns it ([tags.md](tags.md#managing-secret-entries-from-an-agent)).

## Inputs and results

- `node` includes the running build, startup status and agents. `message`
  takes the agent name and `body.text`. It delivers text directly. `stream`
  and `watch` return two seconds of server-sent events. Watch includes recent
  history and defaults to level 1. `session` gives the attach coordinates.
- `spawn` takes a body with `profile` and optional `name`, `tags`, `channel`
  and `seed`. Task actions take the task ID as name. For `edit_task` pass
  changed fields such as `title` or `description`. For `comment_task` pass
  `comment`, for `priority` pass `priority`, and for cancellation pass `reason`.
- `harvest_file` takes the harvest ID and `query.path`, returning base64.
- `config_check` checks the current node's file. `config_rollback` takes
  a Git ref as name. To leave a pin use `config_sync` with `query.branch`,
  then reload. Default sync uses the UI's automatic reload. Migrations plan
  by default. Pass `body.names` for name mappings, `body.assign` for profile
  assignments and `body.apply` set to true to write.
- Diagnostics pair recent matching log events with live hook and startup
  state, confinement caveats or the last reported budgets. They do not execute
  a command, open a tunnel or submit a synthetic budget report.

## Operation reference

Each route uses the same JSON fields as the corresponding UI or CLI request.
A dash indicates an operation implemented directly by the daemon.

| Operation | Minimum tier | Local API |
|---|---|---|
| `accept_task` | admin | `POST tasks/{name}/accept` |
| `add_binding` | root | `POST bindings` |
| `add_subject` | root | `POST identity/subjects` |
| `agents` | admin | `GET temp` |
| `backends` | admin | `GET backends` |
| `bind` | root | `POST identity/bindings` |
| `bindings` | admin | `GET bindings` |
| `budget` | admin | `GET budget` |
| `bundles` | admin | `GET bundles` |
| `cancel_task` | admin | `POST tasks/{name}/cancel` |
| `caveats` | admin | `GET caveats` |
| `channel_config` | admin | `GET config/channels` |
| `channels` | admin | `GET channels` |
| `chat_level` | admin | `PUT identity/subjects/{name}/chat-level` |
| `check_update` | admin | `POST node/update/check` |
| `choose` | root | `POST prompts/{name}` |
| `clear_default` | root | `DELETE channels/{name}/default` |
| `collect` | admin | `POST temp/{name}/collect` |
| `comment_task` | admin | `POST tasks/{name}/comment` |
| `config_check` | admin | — |
| `config_rollback` | root | — |
| `config_status` | admin | `GET config/sync` |
| `config_sync` | root | `POST config/sync` |
| `create_task` | admin | `POST tasks` |
| `decide` | root | `POST decisions` |
| `defaults` | admin | `GET channels/defaults` |
| `delete_channel` | root | `DELETE config/channels/{name}` |
| `delete_harvest` | admin | `DELETE harvests/{name}` |
| `delete_person` | root | `DELETE identity/subjects/{name}` |
| `diagnose_egress` | admin | — |
| `diagnose_hook` | admin | — |
| `diagnose_statusline` | admin | — |
| `dismiss_notice` | admin | `POST notices/dismiss` |
| `dismiss_task` | admin | `POST tasks/{name}/dismiss` |
| `edit_task` | admin | `PATCH tasks/{name}` |
| `forget` | root | `DELETE policy/remembered` |
| `grant` | root | `POST access/grants` |
| `grants` | admin | `GET access/grants` |
| `handles` | admin | `GET identity/bindings` |
| `harvest` | admin | `GET harvests/{name}` |
| `harvest_file` | admin | `GET harvests/{name}/file` |
| `harvests` | admin | `GET harvests` |
| `invitations` | admin | `GET identity/invitations` |
| `kill` | admin | `DELETE temp/{name}` |
| `launch_failures` | admin | `GET launch-profile-failures` |
| `launch_profile` | admin | `GET launch-profiles/{name}` |
| `launch_profiles` | admin | `GET launch-profiles` |
| `left` | admin | `GET temp/left` |
| `lineage` | admin | `GET launch-profiles/{name}/harvests` |
| `message` | admin | — |
| `migrate_profiles` | root | — |
| `migrate_workflows` | root | — |
| `mode` | admin | `GET agents/{name}/mode` |
| `node` | admin | `GET node` |
| `notices` | admin | `GET notices` |
| `operator` | root | `PUT identity/subjects/{name}/operator` |
| `people` | admin | `GET identity/subjects` |
| `permission` | root | `PUT identity/subjects/{name}/permission` |
| `person_skills` | root | `PUT identity/subjects/{name}/skills` |
| `person_tags` | root | `PATCH identity/subjects/{name}/tags` |
| `priority` | admin | `PUT tasks/{name}/priority` |
| `profile` | admin | `GET profile-files/{name}` |
| `profiles` | admin | `GET profile-files` |
| `promote_task` | admin | `POST tasks/{name}/promote` |
| `prompts` | admin | `GET prompts` |
| `put_channel` | root | `PUT config/channels/{name}` |
| `questions` | admin | `GET questions` |
| `reject_task` | admin | `POST tasks/{name}/reject` |
| `rejected` | admin | `GET inbound/rejected` |
| `remember` | root | `POST policy/remembered` |
| `release_task` | admin | `POST tasks/{name}/release` |
| `reload` | root | `POST reload` |
| `remembered` | admin | `GET policy/remembered` |
| `remove_binding` | root | `DELETE bindings` |
| `restart` | admin | `POST agents/{name}/restart` |
| `resume` | admin | `POST agents/{name}/resume` |
| `resume_task` | admin | `POST tasks/{name}/resume` |
| `retag` | root | `PATCH agents/{name}/tags` |
| `retry_task` | admin | `POST tasks/{name}/retry` |
| `revoke_grant` | root | `DELETE access/grants` |
| `revoke_invitation` | root | `DELETE identity/invitations/{name}` |
| `rules` | admin | `GET policy/rules` |
| `session` | admin | `GET agents/{name}/session` |
| `set_default` | root | `PUT channels/{name}/default` |
| `set_mode` | root | `PUT agents/{name}/mode` |
| `set_notification` | root | `PUT identity/subjects/{name}/channels/notification` |
| `set_permission_ask` | root | `PUT identity/subjects/{name}/channels/permission-ask` |
| `set_stream` | root | `PUT stream/{name}` |
| `skills` | admin | `GET skills` |
| `spawn` | admin | `POST temp` |
| `start` | admin | `POST agents/{name}/start` |
| `stop` | admin | `POST agents/{name}/stop` |
| `stream` | admin | `GET stream` |
| `tags` | admin | `GET tags` |
| `task` | admin | `GET tasks/{name}` |
| `tasks` | admin | `GET tasks` |
| `unbind` | root | `DELETE identity/bindings` |
| `updates` | admin | `GET node/update` |
| `upgrade` | root | — |
| `view` | admin | `POST view/{name}` |
| `watch` | admin | `GET watch/{name}` |
