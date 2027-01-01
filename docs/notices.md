# Notices and the operational folder

pao tells people what happens on the node: a task was picked up, finished or failed, a reminder came due, an update went through or didn't. These are **notices**. Each one has a level, every notice is kept in a file in the person's **operational folder**, and their chat shows the notices at or above the level they choose (ADR-0148).

## Levels

Every notice is **info**, **warn** or **error**, by what happened:

- **info**: things that went as they should, such as a task picked up, done, commented on or canceled, or an update that went through.
- **warn**: things that may need you, such as a task blocked, paused, waiting on you, taken back or dispatched again, a reminder, or a budget that can't be read.
- **error**: things that failed, such as a task that failed, an agent that couldn't start or whose turn failed, a configuration that was refused, or an update that didn't come back.

Each kind of notice has one level:

| Kind | Level | What it is |
|---|---|---|
| `task-picked-up` | info | A task was picked up by an agent. |
| `task-status` | info | The agent reported another status, such as running again after blocked, or a task was resumed or promoted from a draft. |
| `task-done` | info | The agent reported the task done. |
| `task-comment` | info | Someone commented on the task. |
| `task-edited` | info | Someone edited the task or changed its priority. |
| `task-canceled` | info | The task was canceled. |
| `config-reloaded` | info | The configuration reloaded, including any mount changes waiting for a restart. |
| `restart` | info | What pao found running when it started again. |
| `update` | info | pao updated itself. |
| `agent` | info | An automatic restart succeeded, or a kill harvested work for the person who asked. |
| `node` | info | Anything else pao says about the node, such as an account's budget reading again, a secret being accepted again or mounts waiting for a restart. |
| `task-blocked` | warn | The agent reported the task blocked. |
| `task-waiting` | warn | A task waits on you. An agent-made task awaiting acceptance gets a folder entry and a permission ask in chat. A task no agent can take still sends a notice. The owner also gets one warning when a dispatch wait exceeds `tasks.wait_warn_after` in `pao.yaml` (default `15m`). Tasks with the same owner and reason are grouped. Waiting for a busy agent, a folder held by a running task, or the same trigger’s starting or running task is exempt. |
| `task-paused` | warn | A task was paused. |
| `task-taken-back` | warn | A task was taken back from its agent, such as when the agent exited or someone released it. |
| `task-retried` | warn | A task was dispatched again, by pao after a failed attempt or by a person. |
| `shared-login-withdrawn` | warn | A shared login was withdrawn and the agent stopped for review. |
| `restart-pending` | warn | An agent with a stale tool connection is waiting for a safe restart. |
| `mount-leftovers` | warn | Mounts remain that no live agent owns. |
| `node-change` | warn | A node action was authorized or carried out without operator review. |
| `login-expiring` | warn | An account login expires within 30 days. |
| `secret-refused` | warn | A host refused a secret. |
| `budget-unreadable` | warn | An account's budget can't be read. |
| `reminder` | warn | A reminder trigger fired. Its trigger may set another level. |
| `trigger-failed` | warn | A trigger was paused, or made or fired for you by an agent without anyone seeing it. |
| `task-failed` | error | The agent reported the task failed, or pao gave up on it. |
| `node-change-failed` | error | A node action or the commit of a configuration change failed. |
| `login-failed` | error | An account login expired or the host refused its token. |
| `config-refused` | error | Part of the configuration was refused, such as an agent's skills source that doesn't read. |
| `update-failed` | error | pao couldn't update itself, or the update was rolled back. |
| `agent-failed` | error | An agent couldn't start, a turn of its failed, its session could not restart, or a compaction didn't complete. |

A refused secret is told when a host answers HTTP 401 to a call pao filled the secret into, once per secret until a call with it is accepted again, and then its acceptance. A 401 whose challenge (`WWW-Authenticate`) doesn't offer the scheme the secret was sent in refused the form, not the secret, and isn't told; github.com's Git endpoint answers that way to a token sent as `Bearer`, because it takes a token only as `Basic`. Each refusal is logged with the request's method and path, never its query.

Task notices go to the owning user's notification channel at the level of the notice kind. A new kind of notice gets a level when it is added (`core.NoticeKindLevels`, which a test holds to this table).

Some messages from pao aren't notices, so they always show in chat and aren't written to the folder:
- permission asks: gate questions, task acceptance and interactive prompts;
- an answer to something you did, such as a command or a stream view you opened;
- the message that your operational folder can't be written (see [A failed write](#a-failed-write)).

## How a notice looks in chat

Every notice in chat starts with a bold mark, pao's name and the notice's level, so you can tell at a glance what is a notice and how much it matters:

> **(pao)(warn)**: (automated-notification) Task t-20261230-090000-1a2b3c (Weekly report): agent:writer-1 reported it blocked.
>
> **(pao)(error)**: (automated-notification) Task t-20261230-090000-1a2b3c (Weekly report): agent:writer-1 reported it failed.

An info notice, for a person whose chat level is info, starts **(pao)(info)**. Each channel makes the mark bold its own way: on Telegram it is bold text, on Discord it is written `**(pao)(warn)**`, and `pao chat`, the local channel's client, prints it bold on a terminal (and plain when its output goes to a file or a pipe). The local channel's stream gives each notice its level in a `notice` field, which a message that is not a notice leaves out. The mark uses parentheses rather than square brackets, so no channel needs it escaped: Discord shows no backslashes in it.

A message from pao that is not a notice (a permission ask, an answer to a command, the message that your folder can't be written) starts `(pao): ` with no level and nothing bold, so the level marks exactly the notices. The label after the mark, `(automated-notification)` by default, is the node's `notify_label` ([Tasks](tasks.md)).

## The operational folder

Every person has an operational folder, with nothing to configure: `<state_dir>/operational/<user>/`. pao makes it when the node starts and when a person is added, readable by pao's user alone, and writes **every** notice for that person to `notices.jsonl` in it, at every level. The folder is the complete record, and chat is an extra copy of the notices you choose to see.

A notice is written to the folder of each person it is for: a task's or the node's notice to each operator, whether or not they own a channel, and a notice about an agent to its user, and to the operators as well when that user is not an operator or the agent has no user. A notice about an agent whose user is an operator goes to that user, and not to the other operators, so their folders don't keep it: look in the folder of the agent's user. One exception: when pao reaches that user on no channel of theirs and the notice is at or above their chat level, pao shows it on the channels no one owns, such as the local channel, which are the node owner's, so the node owner's folder keeps it too. The node's owner keeps the notices shown on the local channel, even with no channel of their own. Pao's messages about an agent that go to that agent's stderr bindings follow the bindings, as before, and aren't written to a folder.

### The format

Each line of `notices.jsonl` is one JSON object:

```json
{"time":"2026-12-30T09:00:00Z","level":"error","kind":"task-failed","task":"t-20261230-090000-1a2b3c","title":"Weekly report","agent":"writer-1","owner":"operator","text":"(automated-notification) Task t-20261230-090000-1a2b3c (Weekly report): agent:writer-1 reported it failed."}
```

- `time`: when pao sent it, in UTC.
- `level`: `info`, `warn` or `error`.
- `kind`: one of the kinds above.
- `task` and `title`: the task it is about, where there is one.
- `trigger`: the trigger it is about, where there is one.
- `agent`: the agent it is about, such as the one working the task.
- `actor`: the agent that made the task change, when applicable.
- `owner`: the owner of the task or trigger.
- `text`: the notice's text as chat shows it, its label included, without the `(pao)(level):` mark before it: the level is in `level`.

### Rotation

pao rotates `notices.jsonl` itself, as logrotate would. When a write would take it past the size limit, it becomes `notices.jsonl.1`, `.1` becomes `.2`, and so on, and the oldest beyond the kept count is deleted. The folder never grows past about (kept count + 1) × size limit. Rotation is safe across a restart and across the handoff between pao's supervisor and the node: a lock file, `notices.jsonl.lock`, is held for every write and rotation. Read the files oldest first: `notices.jsonl.5` … `notices.jsonl.1`, then `notices.jsonl`.

The size limit and the kept count are node settings, and the node log uses the same ones and the same rotation:

```yaml
# pao.yaml
logs:
  max_size_mb: 10   # optional: rotate past this many megabytes; 10 by default, at most 1024
  keep: 5           # optional: rotated files kept beside the live one; 5 by default, at most 100
```

A change takes effect after a restart.

## Choosing what chat shows

Each person has a **chat level**. Their notification channel (Access → People → Edit, "Notifications and task results") gets only the notices at or above it. The default is **warn**: info notices live only in the folder, and warn and error go to chat as well as the folder. A person can set their own level over it: **error** to see only failures in chat, or **info** to see every notice there. Permission asks always go to chat.

Set it under **Access → People → Edit**, "Notices shown in chat", or from the command line:

```
pao identity chat-level alice info   # every notice in chat
pao identity chat-level alice error  # only failures in chat
pao identity chat-level alice        # back to the default, warn
```

The channels no one owns, such as the local channel, are the node owner's: they show the notices at or above the owner's chat level. That holds for an operator user's agent notice shown there too: it must pass both the user's chat level and the owner's to be shown, and below the owner's it is kept in both folders and shown nowhere, which counts as delivered. The same holds for any notice that reaches no chat because the chat level of someone it is for held it back, the agent's user's, an operator's or the owner's: it is in their folder, and that counts as delivered. A permission ask is never held back, so one that reaches no one is still an error.

## A failed write

If pao can't write a notice to a person's folder, it sends that notice to their chat whatever its level, and tells them once, in chat, that the folder is failing:

```
pao cannot write to your operational folder /var/lib/pao/state/operational/alice: … Every notice comes to this chat, whatever its level, until it can.
```

Every notice goes to chat until a write works again. If the folder fails again later, they are told again.

## Giving the folder to an agent

The folder is an ordinary folder. Agents can't read it, since it is inside pao's state, unless a tag mounts it, read-only ([A tag's folders](permissions.md#a-tags-folders)). A read-write mount of it is refused when the config loads: pao writes the logs and their locks there, and an agent must not be able to replace them. Then you can ask an agent to look for patterns in what happened:

```yaml
# pao.yaml
tags:
  ops-review:
    mounts:
      - {folder: /var/lib/pao/state/operational/alice, mode: ro, at: operational}
```

An agent carrying `ops-review` reads `~/operational/notices.jsonl` and the rotated files beside it. `<state_dir>/operational` and the folders in it are the only part of pao's state a tag may mount, and only with `mode: ro`. pao gives the folder no other special handling.

## Limiting chat notices

In pao.yaml, set `notice_quiet_hours: "22:00-07:00"` to suppress info from
22:00 inclusive until 07:00 exclusive in node local time. Set
`notice_per_minute: 10` to show each person up to ten distinct info notices
per clock minute. Within that minute identical text and notice metadata
count once. Omit either setting to disable that control. Restart to apply.

After level selection, warn and error bypass both controls and never count
toward the cap. Zero disables the cap and deduplication. Suppressed
copies stay in the folder without a later chat replay. A folder failure
still sends everything. Permission asks, replies and requested streams
are outside this policy.

## Account capacity

Set `max_agents` on an account to limit launches across its profiles.
Zero or omitted leaves capacity unlimited. Each registered agent reserves
one slot until removed, including a stopped agent that can restart. Recovery
keeps existing reservations even above a lowered limit. A full account
refuses new launches without using a task retry. The task-waiting reason
names the account and any stopped agents holding slots. Priority and budget still govern task dispatch.

## Following notices from an agent

A [user log hook](tags.md#log-hooks) sends an agent batches of new records
from its owner's operational folder. The hook has its own minimum level.
For example, an agent can receive warnings even if the person receives
only errors in chat. The hook leaves chat routing and retention unchanged.

The node skips the agent's own entries. A task notice can identify both
the assigned agent (`agent`) and the agent that acted (`actor`), for
example when another agent edits the task. Neither gets that entry back.
An agent that owns the task (`owner=agent:<name>`) also skips the entry.
Node hooks require an admin owner and follow the node log instead.
