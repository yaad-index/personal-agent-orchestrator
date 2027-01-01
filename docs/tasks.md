# Tasks

The `maker` field records which agent requested a task or set a trigger. A firing copies the trigger maker unless an agent asks to fire an operator trigger, in which case that agent is the task maker. Being named as maker grants no access or tags.

A task is a unit of work pao dispatches to an agent (ADR-0036). This page covers what an operator sets up so tasks can run. The model itself is in the ADR.

## Creating one

```
pao tasks create --profile researcher --title "Weekly report" --description "Write it." --done "It is posted." --tag reports
pao tasks list
pao tasks show <id>
pao tasks cancel <id> --reason "not needed"
pao tasks resume <id>
pao tasks dismiss <id>
pao tasks comment <id> "use the staging bucket"
pao tasks edit <id> --description "Write it twice."
pao tasks release <id> --reason "stuck"
pao tasks accept <id>
pao tasks reject <id> --reason "not wanted"
pao tasks priority <id> low
pao tasks create --draft --description "Look into the flaky backup."
pao tasks promote <id>
```

When a one-off ends, check the task log for its harvest ID. If pao kept the working directory, the same entry says whether the harvest was incomplete or removal failed. The operator can find it under **Kept working directories** on the [Agents page](agents.md#agents-in-the-ui).

When an agent reports **blocked**, include the question in that report’s comment. The owner gets one warning. A standing agent can take its next task immediately. pao harvests and removes a one-off and releases its folders. The task waits in **Needs attention** without a timeout, another dispatch or a charge against its attempt limit.

Answer with a comment or edit, or use `pao tasks resume` or `pao tasks retry` to proceed unchanged. Once cleanup finishes, normal dispatch can choose the same standing agent or a different worker. Its brief includes the current task and the retained log, including the question and answer.

`pao tasks dismiss` removes a failed, canceled, blocked or stalled task from Needs attention and its count without changing its status. Retrying a failed or canceled task clears the dismissal. `cancel` is for a task that is not over.

Agents create, read and report on tasks over pao's MCP tools: `create_task`, `list_tasks`, `get_task`, `report_task`, `cancel_task`, `comment_task`, `edit_task`, `release_task`, `promote_task`. Every tag a task carries must be one its creator's own access reaches. An agent with a task-admin tag can also ask to make your tasks and triggers (see "An agent that makes your tasks and triggers" below).

If creation fails, check the named field before retrying. A parent must be an existing task visible to the caller. Choose an ID from the caller's task list or leave out the parent. For each requested tag, an agent must both carry the tag and have a route grant for it. A profile name alone grants no tags.

A task can also be created successfully and wait for an agent. Check its log for missing routing or tool access. Attaching a tool does not give the running agent permission to use it.

In the UI, select a runtime profile and registered tags for a task or trigger. The tags can belong to a new one-off even when no running agent has them. If a previously selected tag is removed from the registry, the editor marks it so you can correct it before saving. `GET /v1/tags` reports whether each tag is registered.

A launch as a person requires at least one task tag or registered profile tag. Launching a one-off gives its owner no special access. If the agent carries no tags, or the owner holds none of its usable tags, a person who owns the task cannot message or watch that agent.

## When an agent exits

On each dispatch pass (normally every five seconds), pao checks the
assignee's original tmux pane. If the session or agent process is gone,
pao records the exit, tells the task owner and returns the
agent's task to open for the next pass. A stopped agent can start fresh.
If another window keeps the old session alive, pao leaves it alone and
skips that agent until the session ends or the agent is restarted.

Silence, an ambiguous pane and a failed probe do not establish an exit.
A task-owned one-off still follows the usual cleanup and attempt limits.
A task already flagged as interrupted waits for reconciliation to avoid
repeating completed edits.

## Recovering an interrupted turn

`pao tasks list` shows `running (interrupted)` when a terminal error matches
exactly one current running report from the same assignee, session and turn.
`pao tasks show <id>` shows the warning and history. The task API keeps
`status` at `running` and adds `interrupted: true`. The flag survives a
restart, comments and log truncation. An unrelated chat failure or an
ambiguous match cannot set it. A missing warning does not prove success.

Inspect the pane, files and external effects before asking the assignee
to continue. Restore access if needed. Ask it to verify completed steps
and report on the same task ID. A new accepted report clears the flag.
When a flagged one-off disappears or stops responding, pao holds the task
without spending a retry or sending the brief again. If the agent cannot
continue, record what remains in the task description before explicitly
releasing it for another run, or cancel it. A release can repeat effects
if the brief still asks for work already completed.

## Commenting on, editing and releasing a task

Whoever may cancel a task may also comment on it, edit it or release it while it is not over: its owner, you, and an agent with a task-admin tag for a task in its view (ADR-0072).

- **Comment.** The comment goes into the task's log and, if the task has an assignee, to that agent's session as a labelled notice, starting the agent if it is stopped. On a blocked task, a comment reopens the task.
- **Edit.** An edit changes the title, the description, the definition of done or the how, and nothing else: not the tags (but a draft's, see [Drafts](#drafts)), attachments, still-ask setting, owner or parent. The edited task is checked as a new one is and refused whole if any field fails. The log keeps each changed field's earlier text. The assignee is told the new text.
- **Release.** A release takes a task that has an assignee and is not paused back from its agent, which is told to stop. The task is open again and dispatched afresh. A one-off working it is removed first, as when a run ends, and the task is not handed out until it is gone. pao may give it to the same agent again.

The task's owner is told of each act someone else makes. An agent's comment, edit and release go to the gate as `pao.comment_task`, `pao.edit_task` and `pao.release_task`, with the task's id, title and owner and what is said or changed. Your own are not asked, but deny rules still apply.

### Standing authorization after someone else's text

A comment or edit on one of your tasks by anyone but you turns its standing authorization off (see "Running unattended" below): from then on every run of it goes to the gate, as if it still asked, including the run after a release. Your own comment or edit does not turn it back on, since an edit may leave someone else's text in a field you did not touch. Read the task, then accept it as it stands, its text and its comments:

```
pao tasks show <id>
pao tasks accept <id>
```

`pao tasks show` marks a task waiting to be accepted. Turning it off and accepting are both in the task's log.

To refuse the text in place of accepting it, reject the task: `pao tasks reject <id> --reason "..."`, "Reject it" on its page, or `POST /v1/tasks/{id}/reject`. A rejected task is canceled and archived, with the reason in its log, and an assignee working it is told to stop. Only a task with text you have not accepted is rejected; cancel any other. Your reject is judged as `pao.reject_task`: deny rules still apply.

A retry is a fresh run: retrying a task with text you have not accepted, a rejected one among them, leaves it waiting, not dispatched, until you accept it.

## Drafts

A draft is a task kept for later and handed out to no one until it is promoted (ADR-0115). Use it to note an idea you do not want to lose but are not ready to run.

- **Making one.** `pao tasks create --draft`, "Keep as a draft" on the New task page, or `draft` on `create_task` and `create_operator_task`. A draft needs only a description. Without a title it takes the description's first line. The definition of done and the tags can wait.
- **While it is a draft.** No agent and no one-off picks it up, whatever its tags or priority. It holds no standing authorization and reaches no agent. Edit it as any task: an edit of a draft may also set its tags (`pao tasks edit <id> --tag reports`, `tags` on `edit_task`). Its tags must be ones its owner holds. A live task's tags are never edited.
- **Promoting it.** `pao tasks promote <id>`, "Promote" on the Tasks page's Drafts tab or on the draft's page, or `promote_task`. The draft is then checked as a new task is: it needs a definition of done and tags, its owner must hold every tag now, its secret must fit its tags, and a priority exempt from the budget is yours alone to promote. A draft that fails stays a draft, and you are told why. Promoted, it is open and dispatched like any other task. The promotion is in its log, and its owner is told when someone else promotes it.
- **Deleting one.** Cancel it. It goes to the archive like any canceled task.

Who may cancel a task may do each of these to a draft: its owner, you, and an agent with a task-admin tag for a draft in its view. An agent never reaches another's draft. A draft with no tags yet is seen only by its owner, as visibility follows tags (an agent with a task-admin tag sees it only when it is yours).

An agent's promotion goes to the gate as `pao.promote_task`, with the whole task. To promote one of your drafts, an agent with a task-admin tag uses `promote_operator_task`, judged as `pao.promote_operator_task`: red, like `pao.create_operator_task`, so it asks you in every mode. `promote_task` refuses your drafts, and `promote_operator_task` refuses anyone else's. A draft promoted by anyone but its owner starts unaccepted: its runs go to the gate until you accept it. A draft of yours an agent promotes that a rule or mode let through, not your answer, is not dispatched at all until you accept it or reject it.

## An agent that looks after tasks

An agent you talk to about your work can be given your view of tasks with a task-admin tag (ADR-0071). Mark a tag's bundle in `pao.yaml`, and put the tag on the agent's file or launch request:

```yaml
tags:
  taskmaster:
    task_admin: true
```

A person sees and acts on tasks they own and tasks assigned to their agents. A tag list grant alone does not give a person access. The operator sees and acts on all tasks (ADR-0155 point 9).

An agent carrying it:
- sees and may comment on, edit, release and cancel tasks of its own user through the gate. Only agents of the node owner gain this access to operator tasks. A list grant alone allows reading. The agent named as grantor keeps owner actions. Maker alone grants no access.
- may ask to create your tasks and drafts, promote your drafts, and set and fire your triggers, as below;
- does nothing else to a task it does not own: it does not report on one, resume one or accept one.

Your grants and the tags the agent carries are read on each call, so revoking a grant or removing the tag (`pao agent tags <name> --remove taskmaster`) narrows its view from its next call. The bundle itself is read at start, like every bundle, so marking a tag or removing the mark applies when pao restarts.

A task, and a trigger's task, may not carry a task-admin tag; pao refuses one that does. Whether an agent may list, read or cancel without asking is your gate policy's to say, for `pao.list_tasks`, `pao.read_task`, `pao.cancel_task`, `pao.comment_task`, `pao.edit_task` and `pao.release_task`.

### An agent that makes your tasks and triggers

An agent with a task-admin tag can ask to make work that is yours, not its own (ADR-0073). Each of these is its own act at the gate, apart from an agent creating its own task, so an answer or rule for one never covers another:

- **Create one of your tasks**, over `create_operator_task`, judged as `pao.create_operator_task`. With `draft`, it makes one of your drafts.
- **Promote one of your drafts**, over `promote_operator_task`, judged as `pao.promote_operator_task` (see [Drafts](#drafts)).
- **Set one of your triggers**, over `set_operator_trigger`, judged as `pao.set_operator_trigger`: a new one, or a replace of one by its name. A replace keeps the trigger's history and does not resume a paused one.
- **Fire one of your manual or scheduled triggers**, over `fire_trigger`, judged as `pao.fire_trigger`, with an optional payload.

An agent with `node-admin` or `node-root` can edit any trigger template in `triggers/<name>.yaml` on your behalf, including call triggers and templates with a named secret attachment. The edit goes through the configuration gate and tiers of ADR-0137 as `pao.node_admin.set_operator_trigger`. On a Git-sourced folder, pao commits and pushes the change under ADR-0140. Editing never shows, issues or rotates a call key. Only you can issue or rotate it with `pao triggers key <name>`.

Use `manage_node_triggers` with `operation: accept` to accept a pending definition with a live operator answer. For agents with both roles, ordinary manual and scheduled firing uses task-admin. Manual runs of call templates use node management. Supplying a per-run `title` or duplicate `target` selects node management. Node managers can manually run call templates without handling a key. Other node management agents fire through `pao.node_admin.fire_trigger`. Both node actions are red in the shipped control-plane group. Only node-root can change a trigger if either the previous or proposed task carries a node management tag. The gate sees `pao.node_root.set_operator_trigger`. Direct agent firing of these tasks remains forbidden. Scheduled and keyed runs can use the definition approved through node-root.

Use `manage_node_triggers` with `operation: list` for every template and its runtime, or `operation: show` and `name` for one. Results include pause state, history and last task when present. Key hashes stay private. To replace a definition use `set_operator_trigger` with the complete template fields, including any priority and checkout.

Use `resume`, `remove` or `rename` with the same name field. Rename also needs an unused `new_name`. It retires history and the call key, keeps pauses and pending acceptance, and leaves existing tasks alone. Issue a new key before calling the renamed trigger. The gate logs each operation separately as `pao.node_admin.<operation>_node_triggers` (yellow by default), or `pao.node_root.<operation>_node_triggers` for protected changes (red).

What it makes is yours and checked as yours: you hold every tag, so the agent need not, but the task may not carry a task-admin tag, and a parent must be a task in the agent's view. Only the task-admin path refuses the following before asking the gate (ADR-0073 as amended by ADR-0145):
- a secret attachment;
- creation of a call trigger;
- replacement of a call trigger.

Neither path can replace a trigger you do not own.

The agent cannot resume, remove or rename a trigger, nor give a call trigger a new key, nor fire a call trigger.

Every such act goes to the gate, and the request carries the whole of what is made: every field of a task; the name, signal and task or reminder of a trigger, and for a replace each part that changes with its earlier value; and for a firing, the trigger's name, owner, task title and tags, and the payload. An unanswered question refuses it. If the trigger changed while you were asked, the act is refused and the agent is told to ask again.

**Your answer accepts it.** If you answered the question, you read the whole of it, so what it made starts accepted, like a task you wrote. If a rule or an earlier "always" let it through, no one read it:
- such a task starts unaccepted and is not dispatched: no agent is assigned it and no one-off is started for it until you accept it (`pao tasks accept <id>`, or "Accept it" on its page), in every mode, skip mode included. Reject it to cancel it instead (`pao tasks reject <id>`, or "Reject it" on its page). While it waits, its log says so, and it holds no trigger's turn;
- such a trigger is unaccepted, and every task it fires starts unaccepted and waits for you the same way, until you accept the trigger (`pao triggers accept <name>`, or "Accept" on its page). Setting the trigger whole yourself also accepts it;
- a manual trigger the agent fires makes a task as accepted as the trigger is.

When an agent creates a task for you without your answer, look on the **Permission asks** channel you chose in Access → People → Edit. The question shows the title, maker, tags and profile. Read the full description on the task page or with `pao tasks show <id>` before deciding. Choose **Accept** (`/pao allow <id>`) to let dispatch proceed or **Reject** (`/pao deny <id>`) to cancel it. Use the task ID shown in the question.

This decision has no `gate.ask_timeout`. You can leave the task waiting and answer later. Answering in chat, on the task page or with the CLI closes the chat buttons. After a daemon restart, you can still answer the original question, but its buttons may stay visible after the decision. Further answers have no effect. Your operational folder keeps the waiting notice with the description and records the answer. There is no second waiting message on your notification channel.

You are told of anything made without your answer. A task or trigger made this way records the agent that made it (`made by` in `pao tasks show` and `pao triggers show`), and its log says whether you approved it or what allowed it. A replaced trigger's log keeps its earlier definition.

A gate rule that allows these acts without asking lets the agent create tasks and schedules with every tag you hold, which run on whatever agents carry those tags. They never run at all until you accept them.

## Where it runs

Select a runtime with `--profile` when creating a task. Drafts may defer this choice until `pao tasks edit <id> --profile researcher --tag reports` before promotion. Set `task.profile` and `task.tags` together on task triggers. Each firing copies those fields unchanged. Signal data only supplies job input.

Operator dispatch requires `orchestrator.owner`. Legacy agent-owned tasks require both a configured user on the owning agent and a route grant to the worker. If the owning user cannot be resolved, the task waits with a configuration message. Person-owned tasks can use workers of that person without a separate route grant, even when the node owner is unset.

An available agent must use the selected profile, carry all requested tags, belong to the owning user (the node owner for operator tasks), have the required tools and secret access, and pass the existing assignment and budget checks. Otherwise pao tries a private one-off using that profile and exactly the task's tags. A checkout or dedicated output channel always needs a one-off. `--how` describes the job without changing startup or instructions.

A task waits with a reason when the selected profile is unavailable or lacks headroom. The dispatcher never substitutes another profile. Check the profile name and account, the owner's grants, and whether the requested tags reach the attached tools and secret.

The grantor authorizes the tags at creation. Removing a tag or its grant from the grantor agent, or removing the tag from its recorded profile or user, pauses affected work. Ending an agent leaves its work authorized. Inspect the log before using `pao tasks resume <id>` as operator.

## Choosing a task's output channel

To start a dedicated one-off on a channel you own, use the channel name
from your node configuration.

```
pao tasks create --profile researcher --title "Weekly report" --description "Write it." --done "Posted." --tag reports --channel updates
pao tasks show <id>
pao stream <assignee> --channel review
pao stream <assignee> --channel local
```

The operator can also set `"output_channel": "updates"` in
`POST /v1/tasks`. This choice requires a launchable profile so the task
cannot redirect other conversations on a shared agent. Without it,
dispatch works as usual and a new one-off starts on `local`.

Use the assignee name from `pao tasks show` to move future output while
the task runs. This works for an existing one-off too. The equivalent
request is `PUT /v1/stream/<assignee>` with `{"channel":"review"}`.
The channel's input agent stays in place. Reader permissions still apply.
To return to local output, choose
`local` explicitly. Clearing a stream removes its restriction to one channel.

The launch choice stays with the task for future runs. A live redirect
belongs to that worker and takes precedence when pao adopts it after a
restart. If the launch channel is missing or no longer permitted at
adoption, the worker starts back on `local` before any valid saved
redirect is applied.

## Priority

A task carries a priority, one of the node's (ADR-0113). With none in the config, a node has `high`, `normal` and `low`, in that order, `normal` the default, and `high` exempt from the budget. A node can set its own:

```yaml
priorities:
  values:
    - {name: urgent, budget: exempt}
    - {name: normal, budget: gated}
    - {name: someday, budget: gated}
  default: normal
```

- **The order:** the values are highest first. Among the open tasks, pao gives an agent the highest priority first, and the oldest first within one.
- **`budget`:** `gated` holds the task back while its account has no budget headroom, as every task was held before. `exempt` lets it be dispatched to an account with a measured limit that would otherwise hold the task. An unreadable budget alone never holds a task. It still spends. On a subscription whose window is used up, the provider itself refuses the calls, so such a task starts and runs into the limit. The task's log and the node's say when a task was dispatched only because of its priority.
- **Who gives an exempt priority:** only you. A task you create, and one fired by a trigger of yours that you have accepted, may carry one. An agent, and a person who is not the operator, gives only a gated priority, at creation and at a change. That holds for a task an agent makes for you, and for an agent's trigger, which is refused when set. An exempt priority is leave to spend past the budget, which no agent has.
- **The default:** a task made without a priority takes the default. `pao config check` notes a default that is exempt, since every task an agent makes without naming a priority would then take it.
- **Changing it:** `pao tasks priority <id> <priority>` changes a task's priority, waiting or worked. It takes effect at the next dispatch; a run under way goes on. Whoever may edit the task may change it, within the rule above. The log keeps the earlier one. Over the local channel it is `PUT /v1/tasks/{id}/priority` with `{"priority": "..."}`. Agents give one at creation with `create_task`'s `priority`.
- **A trigger's tasks:** a trigger's task can name a `priority`, which each task it fires takes.

## Running unattended

By default every tool call a task's agent makes goes through the gate like any other agent's. A call that needs a question fails when no one answers, so a task fired at night stops at its first such call.

A task can instead run under its own standing authorization. Its in-scope calls then run without a question. This applies only when all of these hold:
- the operator owns it (a trigger the operator owns counts);
- it runs on a one-off started for it, not on a running agent;
- every one of its tags is listed in `unattended_tags` in `pao.yaml`. The list is empty by default, so no task runs this way until a tag is listed.
- no one but you has commented on it or edited it since you last accepted it (see "Standing authorization after someone else's text" above), and it was not made unseen by an agent, nor fired by a trigger you have not accepted (see "An agent that makes your tasks and triggers" above).

In scope are:
- pao's tools from MCP servers that carry one of the task's own tags.
- the backend's tools the task names in its tools, such as `Write`. The shell, `Bash`, is never in scope, even named or implied by a script: a shell call always goes to the gate, as below.
- the exec tool of a command grant whose tag the task carries, for the commands that grant admits ([commands.md](commands.md)). A command the grant does not admit is put to the operator, standing authorization or not.

Anything else still goes to the gate, and so does a call from an agent with no task behind it.

To watch one such task anyway, create it with `--still-ask` (or tick "Still ask" in the UI, or set `still_ask: true` in a trigger's task). Its every call then goes to the gate as if it had no standing authorization. The flag can only make a task stricter.

The owner's grants are read again on each call. If the owner has lost one of the task's tags, the call is refused and the task is paused. Its one-off is removed, and what it made is harvested. `pao tasks resume <id>` starts it again on a new one-off once the tag is held again.

A deny rule in the gate's policy refuses its call even here, and even for the operator. Before listing a tag, review what its tools can do and sort their calls into three groups:
- **allow**: runs unasked, the default for a call in scope;
- **deny**: never runs;
- **ask**: the operator is asked first, even here. A call no one answers in time is refused.

Deny and ask are rules in `policy.json` in the state directory: a tool, a regular expression over the call's arguments as JSON with sorted keys, and `"effect": "deny"` or `"effect": "ask"`. A deny is checked first, then an ask, then everything else. Where one tool reaches many things, such as a generic turn-off, match on the arguments. A tool from an MCP server is named `pao.<server>__<tool>` there, for example `pao.ha__HassTurnOff`:

```json
[
  {"tool": "pao.ha__HassTurnOff", "match": "\"domain\":\"alarm_control_panel\"", "effect": "deny"},
  {"tool": "pao.ha__HassTurnOff", "match": "\"domain\":\"lock\"", "effect": "ask"}
]
```

Answering "always" to a question an ask rule raised allows that call once: the rule asks again next time. A tag's red danger group asks the same way, in every mode and here too ([permissions.md](permissions.md#an-agents-permission-mode)); only the node's policy file refuses outright.

A shell command is decided command by command. The line is parsed the way the shell would run it: separators, pipes and subshells split it, and a command run through `sudo`, `sh -c`, `env`, `timeout` or `ssh` is followed into the one it runs. Unless the line only reads (below), each command must be allowed by a rule naming it exactly; a regular expression or a risk level never allows a shell command, though a deny or ask rule still applies to the call's arguments. Answering "always" remembers each command the line runs, as a rule with a `command` instead of a `match`:

```json
{"tool": "Bash", "command": {"binary": "make", "args": ["test"]}, "effect": "allow", "source": "operator"}
```

"Always" alone remembers exactly the command. `/pao always <question> any` remembers each command the line runs with any arguments: `make test` then covers `make build` and `make -j4`. Chat offers it as a button, and so does the UI's Approvals page. Only the arguments are widened: `make test` remembered with any arguments still asks about `make test > out`, `sudo make test` or `/usr/bin/make test`. A program with subcommands, such as `git`, is then trusted with all of them, `git push` included, so the question names the programs it would remember. The rule is stored with its `scope` and no arguments:

```json
{"tool": "Bash", "command": {"binary": "make"}, "scope": "any", "effect": "allow", "source": "operator"}
```

A pao from before scopes refuses a policy file that holds such a rule, as it refuses any field it does not know, and does not start. Before rolling a node back to such a version, take back its approvals remembered with any arguments.

A pao that knows scopes but not the one a rule holds, as after a rollback below a later scope, drops that approval when it starts and warns of it: the command is asked again.

A line that only reads runs unasked, wherever reads do (`read` in `gate.auto_allow`, the default). Every command in it must be a plain call of a reader: `ls`, `cat`, `head`, `tail`, `wc`, `stat`, `file`, `du`, `df`, `tree`, `realpath`, `readlink`, `basename`, `dirname`, `pwd`, `grep`, `rg`, `fd`, `find`, `which`, `type`, `whereis`, `sort`, `uniq`, `cut`, `tr`, `nl`, `tac`, `column`, `diff`, `comm`, `jq`, `date`, `whoami`, `id`, `uname`, `hostname`, `uptime`, `free`, `ps`, `printenv`, `echo`, `printf` or `cd`. A plain call is:
- run by name, not by a path;
- not under `sudo`, a wrapper or an environment assignment;
- redirected only from a file, or into `/dev/null`, or `2>&1`.

So `cd src && grep -rn foo . | sort | head` runs unasked, and `ls > out`, `sudo ls` and `LC_ALL=C sort f` are asked about. `find`, `fd`, `rg`, `sort`, `uniq`, `tree`, `file`, `date`, `hostname` and `printf` can write or run something through some of their options, so for them only the options pao lists are a read: `find . -delete`, `sort -o f`, `rg --pre cmd` and `uniq in out` are asked about, as is any option pao doesn't list. `sed`, `awk`, `git`, `curl` and the rest are never reads.

A web search runs unasked, and so does a fetch of the web: an http or https URL whose host is on the internet. A fetch of this host or its network (`localhost`, `192.168.…`, `10.…`, `169.254.169.254`, or a name that resolves to one) is asked about. To keep every fetch asked, add `{"tool": "WebFetch", "effect": "ask"}` to `policy.json`.

"Always" is never offered for a line that runs a file named by its path, a script (`bash m.sh`, `. ./env.sh`) or a program (`./build`, `/tmp/tool`): what the path names can change between one run and the next. The operator is asked each time, and "always" allows it once.

A line whose parsed form does not say what runs is never allowed by a rule: a variable or substitution, an unquoted glob, a loop or a function, an interpreter reading its code from stdin (`curl … | bash`), or a wrapper pao does not follow (`xargs`, `find -exec`). The operator is asked, with the reason, and "always" allows it once; with no answer it is refused, and the agent is told why.

## Telling the owner

A task's owner is told when someone else changes it, so an owner that is not watching still learns of it:
- it was picked up: once, when its agent has been told of it, not when a handoff fails and pao tries again;
- a status the agent reports, such as blocked, done or failed, except the running it reports straight after the pickup;
- a comment, quoted under the notice as the agent wrote it, as data and not as instructions;
- a cancel, with the reason quoted, a pause, or a resume.

Creating a task and adding a log line send no notice. Pickup and progress notices go to the owning user's notification channel, even when the agent that requested the task runs it. Operator tasks use the operator notice route. No one is notified of their own change. For a pause, the operator receives a single warning. Delivery failures are logged.

Each notice has a level, info, warn or error: a pickup, a done and a comment are info, a block, a pause and a retry are warn, and a failure is an error. Every notice is kept in the operational folder of each person it is for, and their chat shows the notices at or above their chat level, warn by default, so a pickup, a done and a comment are in the folder alone unless they choose info. See [Notices and the operational folder](notices.md) for every kind and its level.

Every notice, and every reminder, starts with a label that marks it as automated: `(automated-notification)`, or what `notify_label` sets in `pao.yaml` (one line, at most 64 bytes), kept as written. In chat the label follows pao's mark: `(pao)(warn): (automated-notification) …` (see [Notices](notices.md#how-a-notice-looks-in-chat)).

## Triggers

A trigger fires a task (ADR-0126, ADR-0139). It is one kind of task template, launched three ways: by hand at any time, by another system's call with its key (a `call` signal), and on a schedule. The schedule is a property of the template, not a kind of its own: a `manual` or `call` signal may carry one beside how else it is fired, and a `time` signal is a template with a schedule that is otherwise started by hand. Every template, scheduled or not, can be fired by hand, and a `call` template answers its key whether or not it has a schedule. A new firing makes an ordinary task, owned by the trigger's owner and named after the trigger, which pao dispatches as above.

Save one template in `triggers/<name>.yaml` beside `pao.yaml`. The filename
supplies the name. An explicit name must match. The owner defaults to
`operator`. Run `pao config check pao.yaml` and then `pao reload`. A failed
check leaves the live templates alone. Commit the files with the rest of the
configuration. A sync applies them through the same reload.

For an existing node, copy only the definition fields (`name`, `owner`,
`signal` and either `task` or `notify`) by hand from each old state record
before starting the new version. Leave the state files in place so the same
names retain history, last task, log and key hashes. Never commit the state
files. Removing a template and reloading retires its runtime, including
its key. A rename counts as removal and creation.

As a shortcut, `pao triggers set weekly.yaml` imports a named definition
from another file, writes the config file and applies it. Commit operator
edits yourself. Agent changes in a Git-sourced folder use the node's normal
commit and push process.

```yaml
# triggers/weekly-report.yaml
name: weekly-report
signal:
  kind: manual      # or call, to also take another system's call; time is kept and needs a schedule
  daily: "07:30"    # optional schedule, node local time; or weekly: "Sun 07:30", or every: 6h (at least 1m)
task:
  title: Weekly report
  description: Write the weekly report.
  done: It is posted.
  profile: researcher
  tags: [reports]
```

```
pao config check pao.yaml
pao reload
pao triggers list
pao triggers show weekly-report
pao triggers fire weekly-report --title "Report for week 42" --payload "anything the task should read"
pao triggers resume weekly-report
pao triggers accept weekly-report
pao triggers remove weekly-report
```

- A schedule is at most one of `daily`, `weekly` or `every`; a `time` signal must have one, a `manual` or `call` signal may. Adding, changing or removing it keeps the trigger, its history and a call trigger's key; an added or changed schedule counts from when it is set, so it does not fire at once for a time before it existed. `pao triggers list` shows a manual or call template's schedule after its kind, such as `call, daily 07:30`. `daily` and `weekly` follow the node's clock, so a firing stays at its time of day across a change to or from summer time. `weekly` names a day by its first three letters, in any case. `every` counts from the last firing.
- pao checks schedules about once a minute, so a firing may come a minute or two late. Exact-time work belongs to the system's own scheduler. A trigger whose times were missed while pao was down fires once at start, for the latest of them.
- Different targets can queue while earlier work is active. A trigger's tasks run one at a time, in the order they were made (a higher priority first, as for every task): the next is dispatched once the one before it is done, failed or canceled. A task waiting its turn stays open, and its log says which task it waits for.
- A task whose one-off asks you a question (an approval, or a menu on its screen put to you) gives up its turn at once, so the trigger's next task goes on. The one-off is kept, waiting in the call that asked: your answer reaches it, and the task carries on beside the next one, without taking the turn back. Its log says it gave the turn up. The question still times out after `gate.ask_timeout`, as other gate questions do. If the one-off holds a read-write folder, from its tags, that the next task's one-off would also need, and one of them may hold it only alone, the next task waits for it and you are told once.
- If dispatch waits longer than `tasks.wait_warn_after` in `pao.yaml` (default `15m`, for example `tasks: {wait_warn_after: 5m}`), the owner gets a `task-waiting` warning with the task, elapsed time and reason. Tasks due together for the same owner and reason share one notice. A change of reason or a new wait after running starts a fresh timer. The warning never repeats during the same wait, and clearing it sends no notice. Queueing behind a busy agent, a read-write folder held by a running task, or an earlier task of the same trigger that is starting or running is quiet. A folder held by a missing agent still warrants a warning.
- Unless [interrupted](#recovering-an-interrupted-turn), pao takes back a task when its assignee stops answering. With no question of its waiting on you, no call of its running, and no task report, output or delivery for `tasks.unresponsive_after` (30 minutes by default, at least 1 minute), pao takes the task back from its assignee. It removes a task-owned one-off and leaves any other agent running. The node setting `tasks.max_attempts` (default 3, minimum 1) limits failed launches, lost one-offs and idle reclaims together for each task. While attempts remain, the task returns to normal dispatch. When the task reaches the limit, pao fails it and tells its owner. A long command is a call running, so it is never taken as silence. Time spent waiting on your answer is not silence either: the interval starts afresh once the question is answered, denied or times out. After pao restarts, it reads each agent’s transcript first, so a call it started before the restart still counts as running.
- A task never fails only because nothing can run it yet. While a folder it needs is held read-write by another agent, no agent carrying its tags is ready, or the selected profile's account has no budget headroom, the task stays open, its log says what it waits for, and pao keeps trying, with no limit on the tries and no backoff. While the same agent holds the same read-write folder, the task logs the wait once. A different holder or folder gets a new entry. Each pass walks the open tasks oldest first (a higher priority first) and dispatches each one that can go now, skipping the ones that cannot; a skipped task is looked at again on the next pass in its place. So a waiting task is never pushed out by a growing timer, and the oldest one takes a folder on the first pass after it is free. One-off starts that could hold the same read-write folder begin in that order, one after another; a start with no folder in common begins at once, and a task canceled while it waits its turn is never started.
- A task whose one-off cannot be started for any other reason, or is not ready in time, is tried again after five minutes; one whose one-off goes away while it holds the task is released and dispatched afresh unless flagged as interrupted. Each counts toward `tasks.max_attempts`. At the limit, the task fails, its owner is told why, and the trigger's next task goes on.
- Each firing copies the trigger owner, grantor and launch identity. The grantor authorizes the tags when the trigger is set. Revocation pauses the trigger until an operator resumes it.
- Use `--title` to name the task for one firing. Omitting the title or passing an empty string uses the template’s title. The saved template stays unchanged.
- A payload given when firing is put in the task's description, as text to read. It changes nothing else about the task.
- Removing a trigger leaves the tasks it made as they are.

### Repeated signals for the same target

When a trigger already has an active task for the same target, pao logs a skip and returns that task's ID. The original task keeps its payload. Open, assigned, running, blocked and paused tasks count until done, failed or canceled. Another trigger can work on the same target independently.

For changing event bodies, supply a stable, case-sensitive target with `pao triggers fire review --target item-42 --payload "new comment"`, the manual fire JSON field `target`, or `POST /v1/signal/review?target=item-42`. Include the project and item type if numbers can overlap. The target is for matching only. Keep the details the task needs in the payload.

Without an explicit target, pao uses the trimmed payload or, if empty, the title override. A payload consisting of a pull request or issue URL matches the same item across comment fragments and query strings. With neither value, each manual start or schedule tick makes its own task. Reminders always fire. Tasks from before this feature have no recorded target.

To queue every event, set `allow_duplicates: true` under `task` in the trigger YAML or select **Allow multiple active tasks for the same target** in the editor. Dispatch still follows the trigger's usual queue rules.

### Templates

A template is a trigger that makes a task. In the UI, "Save as template" on a task's page opens a new template filled in from that task, and the **Templates** tab of the Tasks page lists every template in two groups: **Scheduled**, the ones with a schedule, each a card showing its schedule; and **Unscheduled**, the ones run only by hand or by a call, each on one line with a note box (the payload). Every template has **Run now**, which fires it, as `pao triggers fire` does. A template's edit page has **Add a schedule**, the schedule's fields, and **Remove schedule**, and a template's page shows its schedule with **Edit schedule** and **Remove schedule**: adding or removing one moves the template between the two groups. "Duplicate" on a task's page fills in a new task from it, and on a trigger's page fills in a new trigger named after it with `-copy`. Nothing is created or saved until you create or save it.

### Reminders

A trigger may carry a message instead of a task: a reminder. Firing it sends the message to its owner, with no agent and no task. Each operator receives reminders on their notification channel. An agent's reminders follow the same route as notices about that agent.

```yaml
name: stretch
signal:
  kind: time
  every: 2h
notify: Stand up and stretch.
```

A reminder is a notice at warn, since its owner asked for it, so it reaches chat unless the owner's chat level is error. `level: info` or `level: error` beside `notify` gives it another level ([Notices](notices.md)). A trigger that makes a task has no level.

A reminder fires every time it is due, since there is no task to wait on, and it has no tags to check, since it reaches only its owner. A payload given when firing it is added under the message. Reminders ignore any supplied title because they send a message without creating a task. pao's existing reminders are unchanged; nothing has been moved onto triggers.

### Fired by a call

A trigger of kind `call` is fired by another system calling pao, and may also have a schedule. After loading the file, issue its first key explicitly. Editing, reloading and syncing keep the key, even across a temporary switch to another signal kind. Only a call signal accepts it. A config-only rebuild needs a new key.

```
$ pao triggers key alert
key: pt_…
```

pao keeps only a hash of the key, so store the key where the caller reads it. The caller fires the trigger with:

```
POST /v1/signal/alert
Authorization: Bearer <key>

the body: text the task is given to read
```

To name just this task, add a URL-encoded `title` query parameter, for example `POST /v1/signal/alert?title=Check%20disk%20%2341`. An absent or empty title uses the template’s title. The body remains the payload.

The answer is `202` with the id of the task it made or reused, `409` if the trigger is paused, and `401` for anything else: a wrong key, or no call trigger of that name. A key fires its own trigger and nothing else. The operator's token is not a key, and a key gives no other access to pao. `pao triggers key alert` replaces the key; from then on the old one fires nothing. The call reaches pao's own listener, on localhost unless `listen` says otherwise, so a system elsewhere needs a way to that address. A payload is at most 4 KiB.

## Secrets

A secret's tags are its access (ADR-0109). Every agent that carries one of a secret's tags has the secret, whatever kind of agent it is and whatever its mode, and only those: a secret with no tags is no agent's. `pao config check` notes each such secret. A task that names a secret routes by its tags like any task: to a free agent that carries its tags and one of the secret's, or to a one-off from a profile that does when none is free.

```yaml
secrets:
  - name: review-token
    env: PAO_SECRET_REVIEW        # or: file: /path/to/file
    tags: [review]
```

- **Who may name it.** A secret with `tags` may be named only by a task that carries one of them, the operator's tasks and a trigger's included. A task carries only tags its creator holds, so the tags bound who can put the secret to work. A task already created is not checked again when you add `tags`.
- **Grants and revocations hold at once.** Whether an agent has a secret follows the tags it carries now. Granting a tag, or taking one away, needs no restart. Adding a secret to the configuration does: an agent learns of the node's secrets when it starts.
- **How it is given depends on the secret.** A secret that names hosts is put into the agent's calls at its egress, and the agent never holds the value. A secret that names none, such as an ssh key or a password a command line reads, is given as a file, and the agent holds the value.

### An injected secret

A secret that names hosts is put into the agent's calls (ADR-0049). The operator names the hosts it may go to and the variable the agent gets a placeholder in:

```yaml
secrets:
  - name: acme-token
    env: PAO_SECRET_ACME
    inject:
      hosts: [api.acme.example, acme.example]
      env: ACME_TOKEN
    tags: [acme]
```

- **A placeholder, not the value.** An agent that carries one of the secret's tags when it starts has a placeholder in `ACME_TOKEN`; any other agent has no such variable. pao's proxy replaces the placeholder with the real value in a request header or URL path on its way to one of the listed hosts, but only while the agent still carries one of the secret's tags, checked at each request. A tag it loses stops that at once; a tag it gains gives it the placeholder at its next start, and until then a task naming the secret is not given to it while it runs. It puts the placeholder back if a response echoes the value. The placeholder works nowhere else. The value is read for each request and held no longer. The brief names the variable and the hosts.
- **Path authentication.** For an API that requires a token in the path, put the placeholder where the token belongs, even within a segment such as `/bot${ACME_TOKEN}/getMe`. The proxy escapes the replacement as part of that segment. It leaves the query string and request body alone. Prefer a header where supported because upstream services may log request paths.
- **The hosts are the operator's.** A task names only the secret. Where the value may go is set here, because a task can be written by another agent.
- **Several secrets may share a host.** The placeholder a request carries says which one is put in.
- **Several secrets may share a variable under different tags.** For example, each user's own token can set `GH_TOKEN`. The agent gets one placeholder for the variable, for the secrets whose tags it carries when it starts. At each request, pao puts in the one of those whose tag the agent carries at that moment. pao refuses a configuration where two secrets without tags, or two secrets that share a tag, set the same variable. It also refuses to start an agent that carries tags giving it two such secrets. A request made while the agent carries more than one such tag is refused. `pao config check` reports each profile that would be refused.
- **Every agent's https goes through its proxy.** Every agent is confined, and its only way out is its own proxy.

### A file-held secret

A secret that names no hosts can't be put into calls, so it is given as a file:

- **The file and its path.** pao puts the value in a file only the node user can read, in a directory of the agent's own outside its working directory. The file is there while the agent carries one of the secret's tags, and pao checks every few seconds. An agent that carries one of the secret's tags when it starts has the path in `PAO_SECRET_<NAME>`, whether the file is there or not; one that gains a tag later has it from its next start. The brief names the path too. The value itself is never in the brief, the task file or any channel.
- **The agent holds the value.** Unlike an injected secret, there is no placeholder to stand in for it.
- **Wiped.** The directory is removed when the agent's session ends, and any left over is removed when the node starts.
- **A file-reading tool is needed.** The agent reads the value from the file, so it needs the harness's Read tool or a shell. An agent that has neither can't use the secret, and it will report the task blocked.

### What a one-off reaches

One-offs can download dependencies and access public services through HTTP and CONNECT without adding hosts to `profile.egress.pass`. Existing pass entries remain valid. The [outbound address blocks](permissions.md#outbound-connections) take precedence over all host settings. Only configured HTTPS injection hosts receive credentials from the proxy. A one-off receives no node SSH signing socket.

## Ownership and upgrade

The owner is `operator` for the node owner and `person:<name>` for another user. An agent makes work for its user. It appears as both maker and grantor unless it asks to use operator authorization through the gate. A trigger can name an owner in `owner:`. An agent setting its own trigger uses its own user. Direct creation by a person remains disabled.

Trigger templates accept only `operator` or `person:<name>` as owner. Editing a trigger preserves its owner and grantor. To take over an agent-set trigger, remove it and recreate it as operator.

Back up the task and trigger stores before upgrading. Startup rewrites legacy ownership before dispatch or firing. For a missing agent, the operator takes ownership and tagged work pauses for inspection. The old agent remains the grantor. Review the log and paused queue after upgrading. Restoring the backup is necessary to downgrade.
