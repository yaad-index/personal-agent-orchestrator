# Running pao as a service

pao runs each agent in a session of its own tmux server. When pao starts, it takes back every configured agent whose session is still running, so an agent keeps its conversation across a pao restart ([ADR-0051](../adr/0051-agents-outlive-a-pao-restart.md)). That only works if stopping pao doesn't stop the tmux server with it.

pao starts the tmux server itself the first time an agent comes up, so the server is pao's child. A service manager that stops a service's whole process group takes the server down too, and every agent with it.

## systemd

With systemd, set `KillMode=process` in pao's unit. Stopping or restarting the service then ends only pao itself, and the tmux server keeps running:

```ini
[Service]
ExecStart=/path/to/pao run /path/to/pao.yaml
Restart=on-failure
KillMode=process
```

systemd logs that it found a left-over process when the service starts again. That process is the tmux server, kept on purpose.

To end every agent as well, stop the agents first (`pao agent stop <name>`, or `pao kill` for a temporary agent, which harvests), or kill the tmux server yourself: `tmux -L <tmux_socket> kill-server`.

## What a restart keeps and what it doesn't

- **Configured agents** are taken back as they are. Their token for calling pao is kept in the state directory, readable by the node user alone.
- What an agent writes while pao is down is in its own context, but is not shown to anyone: pao follows its transcript from where it stands when pao starts again. A reply finished during a restart doesn't reach the chat. Ask again, or read the agent's terminal.
- **Temporary agents**, task one-offs included, are taken back too, as configured agents are (ADR-0093). pao keeps a record of each one while it exists, in the state directory, readable by the node user alone. An agent taken back keeps its name, tags, channel, the channel it answers on, and its launcher's reach, and ends only by its kill. A task one-off behind the egress plane loses its proxy, its injected credential and its run's secrets with the old process, so it reaches nothing outside until its task ends.
- **Sessions pao has no record of**, such as a temporary agent started by a pao from before these records, keep running but take no messages. pao tells the operator which sessions it found and leaves them running, never ending one by itself. End one with `pao kill <name>`, the **End and harvest** button under "Left by a restart" on the Agents page, or `/pao kill <name>` in chat: pao stops its session, keeps what is in its working directory as a harvest (the operator's to read, since pao has no record of its tags), and removes the directory. **End without collect**, `pao kill --no-collect <name>` or `/pao kill <name> --no-collect` ends it the same way but keeps nothing: the directory is removed with no harvest (ADR-0092). Until then its name can't be started again, and pao says how to end it.
- A temporary agent's working directory whose session has ended, while pao was down or since, is harvested and removed when pao next starts, or when its name is started again. A recorded agent's harvest carries its recipe and tags, as its kill's would. A directory is removed only after a complete harvest; otherwise it is kept and pao says where.
- A pending approval question is gone. The agent's tool call was refused when pao stopped, and the agent may ask again.
- An agent's link to pao's tools is not kept. Its MCP session lived only in the old pao process, so the new one answers a call on it with "session not found" (404), though the agent's token still works. A harness that does not open a new session, as Claude Code doesn't mid-conversation, has none of pao's tools (`report_task` among them) until it is restarted. pao says which agents it took back, and marks each one stale on the Agents page, in the node's agent JSON and in `pao agents --all`, until pao starts it again (`pao agent restart <name>`) or it reaches pao on a new session. The mark is apart from a temporary agent's idle or unused flag. Restarting the agent is the first thing to try when one errors after a pao restart, at the cost of its conversation.
- A restart of the tmux server, or of the host, still ends every agent.

## Turning an agent's own tools off

A backend ships tools of its own. Some don't fit an agent that people talk to through a chat. Claude Code's multiple-choice question (`AskUserQuestion`) and plan mode (`EnterPlanMode`, `ExitPlanMode`) open a dialog in the agent's terminal and wait there for an answer. A chat can't give that answer, so the agent waits for good.

Turn tools off for every agent in `pao.yaml`:

```yaml
profile_defaults:
  tools:
    disable: [AskUserQuestion, EnterPlanMode, ExitPlanMode]
```

This is the recommended default for any node whose agents are reached through a chat. pao turns nothing off on its own: without this block every agent has all its backend's tools.

A template, or a recipe's profile, can give its own list. That list replaces the default; it isn't added to it:

```yaml
# profiles/notes.yaml
tools:
  disable: [AskUserQuestion, EnterPlanMode, ExitPlanMode, Bash]
```

An empty list (`disable: []`) gives that agent every tool back. Tools are named as the backend names them. With Claude Code, a turned-off tool is removed from the agent's tool list, and nothing the agent's own settings say can give it back.

A backend that can't turn its tools off refuses a profile that asks it to, whether the list comes from the profile or from `profile_defaults`. pao says so when it loads the configuration.

## An agent's own working directory

An agent reads and writes the files in its own working directory without the gate asking anyone (ADR-0085): `Read`, `Write`, `Edit`, `MultiEdit` and `NotebookEdit` on a file there are allowed, shown as `workdir`. A deny or an ask rule still comes first, and so does a task's standing authorization that no longer holds. Everything that leaves the directory is gated as before: a file outside it, another agent's directory, a shell command (even one that only touches the directory), a command run through pao, the network.

What counts as inside is where a file really is: the path is resolved through every symbolic link first, so a link pointing out, or `..` out, is outside. A few places inside stay gated, because writing there would reach past the directory:

- the backend's own settings (`.claude`, anywhere in it), which could change the agent's hooks and so its gate;
- `.git`, whose hooks run on the next git command;
- a file with a second hard link, which may be a file outside under another name;
- pao's own places, where a working directory holds them: its state, its configuration's directory, the profiles, agents and recipes directories, skills sources, secret files and the mesh key. An agent editing its own agent file could raise its own tags. A temporary agent's directory, which is inside pao's state, is its own.

A configured agent's working directory is whatever its file names. Give it a directory of its own: the agent owns everything in it.

### Its inbox, and copying, moving and removing its files

What is sent to an agent is kept in its inbox, a directory of its own in pao's state, outside its working directory. The agent owns its inbox as it owns its working directory, under the same rules (ADR-0086). Another agent's inbox, and the rest of pao's state, stay gated.

pao offers every agent but the governor three tools for its own files, which run unasked:

- `copy_file` copies one file, any content, to a new path: an attachment from the inbox into the working directory, say. The copy keeps the file's mode.
- `move_file` moves one file to a new path.
- `remove_file` removes one file.

Each takes absolute paths. A copy or a move never replaces a file already there, and directories missing on the way are made. A path that isn't one of the agent's own files is refused, not asked. The agent's shell, which is asked as before, is the way to anything else.

Media in the inbox is still removed after `inbox_days`, wherever in the inbox the agent has put it.

## A channel is one conversation of one owner

A chat channel is one conversation and the one person it belongs to. pao acts on a message only when it comes from that conversation and from that person. Anything else, whoever sends it and wherever it is sent, reaches no agent and is answered with nothing. That covers a group the bot was added to, another topic of the same group, the owner writing somewhere else, and anyone else writing in the channel's own conversation. The one thing pao answers outside a channel is `/claim` with a token, by which an owner makes a conversation a channel defined in the UI (see the management UI below); it reaches no agent either. Each such message is kept in the record of rejected messages, with its sender and its text, for you to read (`pao inbound rejected`, or the UI's rejected page). Everything the channel shows goes to that one conversation. pao's own questions and notices are the exception: they also go to the owner's private conversation with the bot, where nobody else reads them, and a button pressed there is the owner's answer.

```yaml
providers:                # platform connections, defined here only
  - name: bot1
    kind: bot
    credential_env: PAO_BOT_TOKEN
  - name: bot2
    kind: bot
    credential_env: PAO_TEAM_BOT_TOKEN
channels:
  - id: 1
    name: chat
    provider: bot1
    owner: alice          # the subject the channel belongs to
    target: private       # alice's private conversation with the bot
  - id: 2
    name: team
    provider: bot2
    owner: alice
    target: "-1001234567890/42"   # topic 42 of the group, or just the group's id
    groups:
      - id: "-1001234567890"
        name: team
        members: operators
```

A channel whose target is a group lists that group, and only that group, under `groups`. A channel whose target is `private` lists none. Both `owner` and `target` are required: a configuration without them doesn't load.

A provider is the connection a channel is carried on: its `kind`, its credential and the adapter's `options`. It is defined in `pao.yaml` only, never from the UI or in the file pao manages. Its credential follows the same rules a channel's did: it is named, as a variable or one of the node's secrets, never written in the file, and where it is read from is that provider's alone. A provider is one connection to its platform, with one bot, and carries every channel put on it: one bot can serve the owner's private conversation and a group's topics as separate channels. On one provider a conversation is one channel's, and an owner has at most one private channel.

A provider of kind `gateway` is a bot that receives over a websocket gateway and sends through an HTTP API. It takes three options:

```yaml
providers:
  - name: gw1
    kind: gateway
    credential_env: PAO_GATEWAY_BOT_TOKEN
    options:
      api: "https://<service>/api/v10"   # the HTTP API, with its version
      gateway: "wss://<gateway host>"    # the gateway, without a query
      message_limit: 2000                # optional: the longest message sent; 100 to 2000
```

Its channel's target is `private`, a group channel's id, or a thread's id. The bot is asked for messages in group channels and in private conversations, and for their text. The service makes the bot's owner turn on that last one, its message content intent, in the bot's settings. Without it the service closes the gateway, and pao logs that the intent is to be turned on and tries again every minute. A credential the service refuses is logged the same way. A person can write to the bot privately only where they share a group with it.

The bot reads every group channel it is let into, and every message there that is not its channel's owner's is recorded as rejected. Let it into the channels it serves. A message from another bot, or one posted through a webhook, is recorded and never answered. Nothing pao sends there mentions anyone, whatever the text names, and a link in it shows no preview. A question's actions are buttons under it, up to 25. An action whose command is longer than 100 characters gets none and stays a typed command. A press is answered in a message only the presser sees, and once the question is settled its buttons are taken away and the outcome is shown under it. Photos, files and voice notes are taken as on any channel, each attachment of a message on its own, with the message's text as the first one's caption. A file asked for with `/pao file` goes to the person who asked, privately, also when they asked in a group channel, and a press of a file's button answers with the file where only the presser sees it. A link asked for with `/pao browser` goes to them privately in the same way. The bot sends a file of at most 10 MB.

A person is bound on a provider, not on a channel: the sender id the platform gives is the connection's, whichever of its channels the person writes in, so `pao identity bind` takes the provider's name. pao places each message in the channel of the conversation it was written in, or for a private message, in the private channel of the person it comes from. A message that belongs to no channel is recorded as rejected under the provider's name. A node upgraded from a version that bound people on channels moves those bindings onto each channel's provider at its first start, after keeping a copy of the identity store beside it (`identity.db.pre-provider-<time>`); a person bound to two different subjects on one provider stops the start, naming both, with nothing changed. To get past it, put those channels on providers of their own again, start, revoke one of the two bindings, and put them back on one provider.

A channel is also one agent's: its default agent. Everything the owner writes there goes to that agent, and the channel shows that agent's words and pao's own, and no other agent's. Every line pao sends a person, in any channel, starts with `[pao]: `: a notice, a question, an error, the answer to a command or to a button, and a file's caption, so it is never taken for the agent's words. The mark is fixed. Addressing another agent from the channel, by name or by a tag, is answered `only <agent> is reached from this channel.` and goes nowhere. A channel with no default agent reaches none. Every agent belongs to a user, named in its profile (ADR-0078); an agent file without `user:` stops the node at start, naming the file:

```yaml
# agents/notes.yaml
name: notes
profile: claude-code-sonnet
tags: [alice]    # its owner tag, the same person as user:
user: alice      # only a channel alice owns may be this agent's
```

An agent carries exactly one owner tag, the tag of its user's name (ADR-0065). Any tag equal to a person's name is taken as an owner tag, so an agent carrying another person's name, or two people's names, stops the node at start, naming the agent; a save from the UI is refused the same way.

A temporary agent belongs to a user too, found from whoever launched it, and carries their owner tag (ADR-0078). The operator acts for the node's owner, named in `pao.yaml`:

```yaml
# pao.yaml
owner: alice    # the person the operator's agents belong to
```

At its first start, if no person of that name exists, pao adds the owner as a person and makes them an operator, and logs it. A person who already exists is left as they are. Until the owner has a channel of their own, pao asks and tells them on the local channel, which the UI shows.

So an agent the operator spawns, from the command line, the UI, a chat command or a task the operator owns, is the owner's. `pao spawn --user <person>`, or the UI's "Belongs to", gives it to another person on the node instead; a name that is no person is refused. An agent an agent spawns is its launcher's user's. With no owner set and no user named, the operator's spawn is refused. Whoever launched a temporary agent reaches it while it exists, with no grant: it can message it, watch it and kill it, an agent's kill still asking the gate. The Access page lists it under its launcher.

An agent the operator launches onto a chat channel is that channel's agent too, from the one launch: it answers what is written there, as well as talking there (ADR-0079). The local channel has no default agent, so a launch onto it binds output only. A launch onto a channel that isn't its user's, or that is a log channel, is refused before anything is made. A channel that already has an agent refuses the launch unless it says take over: `pao spawn --take-over`, `/pao spawn <recipe> [name] --take-over`, or Take over in the UI's form, which shows which agent answers there now. A launch that takes over answers on the channel until it ends, by its kill, or by its session ending while pao is down, and the agent it took the channel from then gets it back, unless the channel's default was changed in the meantime. An agent's launch, the master's for another node's agent, and a task's one-off stay output only.

A person's name is a tag too: on an agent it marks the agent as theirs (ADR-0065). So a person can't be added under a name that an agent already carries as a tag, unless that agent's `user` is that person, nor under a name a recipe carries, since every agent spawned from it would carry that person's name beside its own user's. Rename the tag or pick another name for the person first. While a recipe can't be read, no one is added, since that recipe might carry the name.

Setting a channel's default agent is refused unless the agent's `user` is the channel's `owner`, a temporary agent's included. An agent is the default of one channel at a time: making it another's moves it there. pao warns at start about a channel whose owner is no subject it knows, since that channel acts on nothing until the subject is added.

An agent reads each message as its text alone. With one owner to a channel, who sent it is not in doubt. Where it would be, as when agents talk to each other, `message_prefix` puts the sender before it: `name` as `[alice]: text`, or `channel` as `[alice@chat]: text`, naming the channel the message came in on. `off` is the default. Set it for the node in `pao.yaml`, or for one agent in its profile, which wins. A message that came in on no channel, such as one from an agent on another node, shows the sender alone under `channel`. Before this setting, every agent read `[sender]: text`; set `message_prefix: name` in `pao.yaml` to keep that.

pao reaches each person on one channel, whatever it has to tell them (ADR-0081): its questions and notices about their agents, a task's result, and the node's own messages to an operator. Each goes there once, not once per service the person is on.
- **Choosing it:** it can be any channel the person owns, a group or a topic too. Set it when the person is added (`pao identity add <user> --permission <channel>`), later with `pao identity permission <user> [<channel>]`, or under **Edit** on the Access page.
- **When none is chosen:** pao uses the first of the person's channels in `pao.yaml`'s order, a private one before a group's, and writes to them privately there, never into a group they didn't choose. `pao identity` and the Access page show which channel is in use.
- **A channel that isn't theirs:** one that is not, or no longer, the person's own isn't used. pao warns and falls back to the first of theirs.
- **Other people's agents:** only an operator answers a gate question, so a question about the agent of a person who is not an operator also goes to each operator, on their own one channel.
- **What an agent says unprompted:** an agent's words with no conversation to answer, such as after a message from another agent, go to each person once (ADR-0087). That is their one channel, where it shows that agent's words, and otherwise the first of their channels that does, a private one before a group's. A channel shows only its own agent's words, so a person whose channels are all another agent's doesn't see them in chat. The local channel shows them too. A reply to a message still goes where the message came from, and an agent's bindings still add their own places.
- **What an agent says working on a task:** pao's message about a task, its brief, a comment, a cancel, a trigger firing it, starts the agent's turn for the task's owner (ADR-0088). What the agent says then goes to the people the task is for, each once, in the same way: the user of the agent that owns it, or, for a task the operator owns, the operators. It never goes to the conversation that last spoke to the agent, a group included. The next message to the agent from a channel starts its turn there again.

Some things are not affected:
- an agent's stderr binding, where it has one, still decides where pao's messages about that agent go;
- an answer to a command goes where the command was sent;
- an agent's bindings still show its output where they name;
- the local channel still shows the node's messages.

An agent may have a log channel, off by default: name it in the agent's profile with `log_channel: <channel>`. It is shown everything the agent says at the `log` level, tool calls and detail its own channel is not shown, and what is sent to the agent too, for watching and debugging it. It must be a group or topic channel of the agent's user, and no other agent's: the user's private conversation is where pao asks its questions, and a log channel takes no input at all. Anything written there, the owner's words, a command or a button press, is rejected and recorded, and none of it reaches the agent. A log channel has no default agent, can't be the channel a person is reached on, and is shown only its agent's output, never another's or a message pao sends to every channel. `/pao log <agent> pause` (or `pao log pause <agent>`) stops sending to it, and `resume` starts again. What the agent says while it is paused is not sent later; it stays in the agent's transcript. A pause lasts until it is resumed or pao starts again.

### Photos, files and voice

A photo, a file, a video or an animation an admitted person sends goes to the channel's agent, or to the agent whose message it answers. pao fetches it through the channel's own connection, so the service's credential never reaches the agent, and keeps it in `<state_dir>/inbox/<agent>/`, readable by pao's user alone, never in the agent's working directory. The agent reads where it is, and the caption on the next line:

```
[photo: /var/lib/pao/state/inbox/notes/20261129T180000Z-1a2b3c4d-photo.jpg]
what is this?
```

A file is named with its type and size: `[file report.pdf (application/pdf, 1.2 MB): <path>]`. The agent opens it by that path, which works because pao's gate allows its reads, and keeps it by copying it into its working directory with `copy_file` (see "An agent's own working directory" above). A caption is only ever the message's text: never a command, an address or a registration.

A voice note or an audio file is transcribed, where the node has somewhere to send it. Name an OpenAI-compatible transcription endpoint, one with `/audio/transcriptions` under the URL given:

```yaml
speech:
  url: http://stt.lan:8123/v1     # pao posts the recording to <url>/audio/transcriptions
  language: en                    # optional: the language spoken; left out, the endpoint tells
  secret: stt-token               # optional: a secret sent as the endpoint's bearer token
  max_seconds: 600                # optional: the longest recording sent; 600 by default
```

The agent then reads what was said, and where the recording is kept:

```
[voice note, transcribed]: turn the hall lights off
(recording: /var/lib/pao/state/inbox/notes/20261129T180000Z-1a2b3c4d-voice.ogg)
```

Without `speech`, a voice note or an audio file is refused, and the recording goes nowhere. A recording the endpoint can't transcribe is refused with why, and nothing is kept. Choose the endpoint knowing a person's voice goes there: one on your own network keeps it there.

Kept media lasts `inbox_days`, 30 by default, and is removed at start and daily after that. An agent's empty inbox is removed with it only once the agent is gone. The management UI never serves it.

Media is taken for any agent of this node, configured or temporary, and only from someone the channel admits (ADR-0080). An agent confined behind the egress plane, a task's one-off, sees its own inbox and no other agent's. Anything else is refused with a reason and recorded on the Rejected page, never dropped unseen: voice without `speech`, a recording longer than `max_seconds`, a sticker or a location, media for an agent on another node, or one too large.

The largest file taken is `inbox_max_mb`, 20 by default, at most 2000:

```yaml
inbox_max_mb: 100   # optional: the largest file taken, in megabytes; 20 by default
```

A file is read whole into memory before it is kept, so set it with the node's memory in mind. A channel whose service hands a bot less has the lower limit: Telegram's public Bot API hands a bot files of up to 20 MB, whatever `inbox_max_mb` says. Behind a Bot API server of your own (the provider's `endpoint`), the limit is that server's: one run in its local mode hands over more, and a file it refuses is refused with the reason it gives. Discord hands over whatever its sender could upload, so there `inbox_max_mb` is the limit.

A file refused for its size is told to its sender where they sent it, with its size and the limit, and whose limit it is:

```
pao could not take the file, so it was not passed on: it is 25.3 MB, more than the 20 MB the channel hands a bot
```

Text sent with media that is refused still reaches the agent, after a note of what it was not given, and the sender is told it was passed on:

```
[a file was sent with this and not passed on: it is 25.3 MB, more than the 20 MB the channel hands a bot]
what does rule 4 say?
```

## The file pao manages

pao never writes `pao.yaml`. Settings the management UI sets go in a second file, `managed.yaml` beside `pao.yaml` unless you name another:

```yaml
managed: managed.yaml   # the default; relative to pao.yaml's directory, or an absolute path
```

With `managed: none`, pao writes no configuration and the UI changes none of those settings. The file is created on pao's first write; until then it holds nothing. It takes channels, written as in `pao.yaml`, and nothing else: any other setting in it is an error.

At start, the channels of both files are joined. A channel, group or topic defined in both, by name or by number, stops pao from loading, and the error names both files; pao never picks one. pao writes the file only with content that loads and that this build's channel adapters accept, and writes it whole, so it is never half-written. Read it, back it up or delete it as you like, but don't edit it while pao runs: pao's next write replaces it. `pao config check` names it.

## Tags: what each tool belongs to

A tag is a bundle of capability, defined once in `pao.yaml` (ADR-0065): the tools it carries, and the danger groups that come with them (ADR-0114).

```yaml
mcp_upstreams:
  - name: ha
    command: [ha-mcp]
    tools:
      HassTurnOn: {}
      HassTurnOff: {}
      GetLiveContext: {risk: read}

tags:
  ha:
    tools: [ha__HassTurnOn, ha__HassTurnOff, ha__GetLiveContext]
    groups:
      fridge:
        level: red
        description: Turns the fridge off; what is in it spoils.
        matches:
          - {tool: ha__HassTurnOff, match: 'fridge|kitchen plug'}
  lights:
    tools: [ha__HassTurnOn]
```

- **An agent reaches a tool by carrying a tag** whose bundle lists it, by the tool's pao-side name `<server>__<tool>`, or `exec` for pao's exec tool. No grant gives an agent a tool; `pao access grant agent:… --tool-tag …` is refused, and says which tag to put on the agent instead. What an agent carries depends on the agent:
  - a configured agent: the tags in its file;
  - a temporary agent: its recipe's tags and its spawn's extra tags;
  - a one-off: while it works its task, its recipe's tags and its task's, every one of which the task's owner held when it was started (ADR-0068). Before it has a task, and once the task is no longer its, it carries nothing;
  - an agent on another node: nothing here.

  A configured agent's tags are read at start, so an edit to its file applies when it is restarted. To change the tags of an agent while it runs, configured or temporary, use `pao agent tags <name> --add <tag> --remove <tag>` (ADR-0068). The change applies from the agent's next call, without a restart:
  - for a configured agent, it is written to the agent's file, held to the same checks as a save from the UI, so a restart keeps it;
  - a task the agent is working that needs a tag it lost is paused, and the operator and the task's owner are told; a configured agent is told to stop and the task is taken back from it, ready for `pao tasks resume`;
  - only the operator's command line and API change tags, and no agent changes its own.

  A person carries tags too, kept on their record and changed the same way: `pao identity tags <user> --add <tag> --remove <tag>`.
- **Who may put a tag on an agent** is the same for every tag, an owner tag such as `alice` as much as one that carries tools, since a tag on an agent decides which tasks it is given and which grants reach it:
  - the operator, in an agent file or a recipe;
  - a spawner, which may give an agent only tags it *holds*, the recipe's as well as the ones it adds, each on its own (ADR-0068). The operator holds every tag. An agent holds a tag only when it both carries the tag and has a grant of its own reaching agents that carry it. Carrying alone never counts, so an agent tagged `alice` cannot start a child tagged `alice` without such a grant. A grant alone never counts either, so an agent gives only tags it has;
  - a one-off takes its recipe's tags and its task's, each of which the task's owner holds.

  No one else may, and never the agent itself.
- **A person reaches a tool by a grant** naming a tag, as before: `pao access grant operator --tool-tag ha` reaches every tool `ha` carries. pao's own tools that no tag carries, such as the governor's `propose_command`, are still reached by a grant naming the tool.
- **A tag with an `exec` block** carries the `exec` tool, and reaches the hosts its block names ([commands.md](commands.md)). Another tag may list `exec` too, which offers the tool and reaches no host: hosts come only from the `exec` blocks of the tags a subject carries.
- **A tag's rules** are deny or ask only, never allow: the tools are the capability, and a rule only narrows it. A rule must name one of the tag's own tools. It binds that tool for every caller, the operator too, whichever tag gave them the tool. Rules join `policy.json`'s at start and are never written into it.
- **A task-admin tag** has `task_admin: true` in its bundle (ADR-0071). An agent carrying it sees the tasks you may see and may cancel them; see [tasks.md](tasks.md#an-agent-that-looks-after-tasks).
- **A tag no bundle defines** is empty: it carries nothing. Owner tags such as `alice`, and `main`, need no entry. An empty one may still be written (`alice: {}`) to document it.
- **Names:** a tag may not reuse an agent's name.
- **Upgrading:** an agent used to reach a tool only by a grant, so carrying a tag starts to give its bundle's tools when you upgrade. pao converts once, and won't start until it has. `pao config migrate` turns each `agent:X → tool-tag B` grant into the tag `B` on agent X's file and removes the grant: X keeps exactly the tools it had. It refuses, listing each:
  - a grant of one tool by name to an agent, which has no tag to become: put the tool in a tag's bundle and the tag on the agent, or revoke it;
  - a grant to an agent that has no file here, such as a temporary agent long gone: revoke it;
  - a tag an agent or recipe already carries that would now give tools nothing granted before. Rename the tag or the bundle, or confirm it with `--confer <agent-or-recipe>:<tag>`.

  Once nothing is left, it records the conversion as `tags-0065` in the state directory, and pao starts. A node with nothing to convert records it at its first start. If the state directory is lost, the check runs again at the next start.
- **Per-tool tags:** a config that still lists `tags:` under an upstream tool stops pao at start. `pao config migrate` moves each such tag into a bundle that lists the tool, keeping the config's other settings and comments, and leaves the original as `pao.yaml.pre-0065`. Every tool keeps exactly the tags it had.

A tag's groups are danger groups like the node's ("An agent's permission mode" below), naming the tag's own tools by their pao-side names, and programs. A group binds what it names for every caller, whichever tag gives the tool, and its name is the tag's own: `power` on a tag is a group of its own, and never stands for the node's or pao's `power`. So a tag only ever raises a level.

A tag no longer holds deny and ask rules. A configuration that still gives a tag a `policy:` is refused at start; `pao config migrate <config>` turns each tag's rules into red groups, `denied` and `asked`, so what was refused or asked is asked in every mode, and keeps the original beside it as `.pre-0114`. To refuse a call outright, put a deny rule in the node's policy file ([tasks.md](tasks.md), "Running unattended").

The registry is read at start: a change to it applies when pao restarts.

### A code host's server under a person's identity

A code host's MCP server, such as GitHub's `github-mcp-server`, acts as whoever its token belongs to. When that is a person, a review it posts is theirs, and an approval from it counts as their approval wherever a pull request needs one. So an agent that reviews through it must post comments only, and never merge unasked.

Tags alone can't hold that line. Approving and commenting are the same tool, `pull_request_review_write`, told apart only by its `event` argument. A deny rule on that argument in the node's policy file, `policy.json` in the state directory, refuses it outright, and a tag's red group asks you about it every time:

```yaml
secrets:
  - name: review-token
    env: PAO_SECRET_REVIEW

mcp_upstreams:
  - name: github
    command: [github-mcp-server, stdio, --toolsets, pull_requests]
    secret: review-token
    secret_env: GITHUB_PERSONAL_ACCESS_TOKEN
    tools:
      pull_request_read: {risk: read}
      pull_request_review_write: {}
      merge_pull_request: {}

tags:
  reviewer:
    tools: [github__pull_request_read, github__pull_request_review_write]
    groups:
      housekeeping:
        level: red
        description: Deletes a pending review, or resolves or reopens a thread, as the token's owner.
        matches:
          - {tool: github__pull_request_review_write, match: '(?i)"method":"(delete_pending|resolve_thread|unresolve_thread)"'}
  merger:
    tools: [github__merge_pull_request]
    groups:
      merge:
        level: red
        description: Merges the pull request into its base branch, as the token's owner.
        tools: [github__merge_pull_request]
```

```json
[
  {"tool": "pao.github__pull_request_review_write", "match": "(?i)\"event\":\"(approve|request_changes)\"", "effect": "deny"}
]
```

- **The deny** is checked before anything else: an operator's answer and a task's standing authorization don't reach past it. It refuses an approval or a change request.
- **The red groups** are asked in every mode, ahead of an "always" answer and a task's standing authorization, for that once alone; one no one answers within `ask_timeout` is refused.
  - `housekeeping` keeps the tool to posting a review unless you say otherwise: deleting a pending review, and resolving or unresolving a thread, are asked. It lists the methods it names, so a method a later version of the server adds is not named. Check the tool's methods when you upgrade the server.
  - `merge` puts every merge to you, even for a task under standing authorization.
- **Each match** reads the call's input as pao reads it, with keys sorted, escapes decoded and no spaces, so an escaped or reordered spelling is the same call. `(?i)` catches a lower-case value or key too.
- **A comment**, or a review left pending with no event, is neither's. It goes through the gate as any write does. A task's standing authorization covers a tool, never one argument of it, so for a reviewer's task it covers every call of the tool the deny and the groups leave.
- **Every rule and group** binds its tool for every caller, whichever tag gives it.
- **The token:** give the server a fine-grained token scoped to the repositories it reviews. The server filters its tools by a token's scopes only for a classic token, so it is not confirmed that a fine-grained token covers every tool you offer. Check each one works when you set it up.

### A server whose credential is an OAuth refresh token

Some servers take only an OAuth 2.0 access token, which the provider makes valid for an hour or so. Give such a server an `oauth` credential and pao renews the access token itself (ADR-0102):

```yaml
secrets:
  - name: events-client
    file: secrets/events-client      # the OAuth client's secret
  - name: events-refresh
    file: secrets/events-refresh     # an empty file; pao writes it

mcp_upstreams:
  - name: events
    url: https://mcp.provider.example/mcp
    oauth:
      auth_url: https://accounts.provider.example/auth
      token_url: https://oauth.provider.example/token
      client_id: 123-abc.apps.provider.example
      client_secret: events-client
      refresh_token: events-refresh
      scopes: [events.readonly, events]
    tools:
      list_events: {risk: read}
      create_event: {risk: private}
```

- **Authorize once**, as pao's user, from the command line: `pao upstream authorize pao.yaml events`. Open the printed link in your own browser and sign in as the account the server should act as. The browser then lands on `http://localhost:8976/callback?…`, which may not load: paste that address back. pao checks it, gets a refresh token, and writes it to the refresh token's file, readable by pao's user alone. It never prints the token. Register that address as the client's redirect URI at the provider, or set `redirect_url` to another loopback address.
- **pao then gets an access token** with the refresh token whenever it has none, or one about to expire. It keeps the access token in memory and presents it as `Authorization: Bearer` to the server's origin alone. The client secret and the refresh token go only to the token endpoint, and a redirect from it is not followed.
- **A provider that replaces the refresh token** gets the new one written to the file before pao uses the access token. If the file can't be written, the call fails.
- **A refused refresh token** (revoked, expired, or a provider limit) fails the call with the provider's error code and a reminder to authorize again. pao asks once per connection, not in a loop. Authorize again, then restart pao if it was already connected.
- **The refresh token is a file secret**, since pao writes it. The client secret may be a file or an environment variable; `pao upstream authorize` reads an environment variable from its own environment.
- **Ask only for the scopes the offered tools need.** Whoever holds the refresh token and the client secret acts as that account within them until the account's owner revokes access.

### A server that asks the operator to confirm a call

Some servers stop a call that has an effect beyond the account pao acts as, such as inviting someone from outside it or deleting something others share, and send back a form asking a person to confirm it. Name the server's answers for allowing and refusing one call, and pao puts each form to the operator (ADR-0103):

```yaml
mcp_upstreams:
  - name: events
    url: https://mcp.provider.example/mcp
    forms: {allow: ALLOW_ONCE, deny: DENY_ONCE}
    tools:
      delete_event: {risk: destructive}
```

- **Only a server with `forms` is told pao can answer one.** Any other gets no form answered, and a server that requires one refuses such a call.
- **The operator gets a question** like any gate question, at the agent's stderr destinations: `agent "a" has called pao.events__delete_event: {…}`, with the server's message quoted under it. Answer `/pao allow <id>` or `/pao deny <id>`. It is for this once: nothing is remembered, and an answer that would set a standing rule at the provider is never sent. No answer within the gate's `ask_timeout` refuses the call.
- **The agent never sees the form**, only the call's result, or the server's refusal as an error.
- **pao answers only a form that comes back as the call's own answer** (MCP protocol version 2026-07-28), so it knows whose call it is. A form the server sends as a request of its own, one that sends the operator to a web page, one with any field but a choice holding both named answers, or a fourth on one call, is declined.
- **The call's time limit stops while the operator is asked**, and starts again in full after the answer.
- **A call may be asked twice:** once by pao's own gate before it is sent, by the tool's level, and once with the server's form, which can say what pao couldn't know, such as who would be told.

### A server that keeps a session per agent

Some servers keep state for whoever uses them: a browser server keeps cookies, logins and passed bot checks. Mark such a server `per_agent` and each agent gets its own, with nothing to set up per agent beyond the tag (ADR-0100):

```yaml
mcp_upstreams:
  - name: browser
    url: http://browser.internal:8931/mcp
    secret: browser-token
    per_agent: true
    tools:
      browser_navigate: {}
      browser_snapshot: {risk: read}

tags:
  browsing:
    tools: [browser__browser_navigate, browser__browser_snapshot]
```

- **One session per agent.** pao opens a session for each agent that uses the server and names the agent on every request of it, in the `Pao-Agent` header. The value is the agent's *handle*:
  - its name, cut to 46 characters, then `-` and 16 random hex digits, so it always matches `^[a-z0-9][a-z0-9_-]{0,62}$`;
  - kept in `agent-handles.json` in the state directory, so the agent keeps it across restarts;
  - never given to another agent. An agent created later under a name used before gets new random digits, so it never sees what the old one left.

  The handle comes from the agent pao authenticated, never from anything the agent sends.
- **Only agents use it.** The operator is no agent, so a call from the operator to a per-agent server's tool is refused. The server's tools are listed through the first agent that asks.
- **A stopped agent** has its session closed. The server keeps its state, and the agent finds it again when it next starts.
- **A removed agent** has its state dropped. pao sends `DELETE` to the server's URL, with the agent's handle in `Pao-Agent`, `Pao-Retire: 1` and the credential. A `2xx` answer, or a `404` for an agent the server keeps nothing for, counts as done. pao sends it:
  - when a temporary agent's record is dropped;
  - at start, for every agent with a handle that the node no longer has. A configured agent is removed by deleting its file while pao is down.

  A server that does not confirm is asked again every ten minutes, and at each start. The handle is not given to anyone meanwhile, so the wait is safe.
- **Only pao may reach the server**, because the handle is pao's word and whoever can reach the server can name any agent. pao refuses `per_agent` on a server that has neither of these:
  - a credential pao holds (`secret`, `credential_env` or `oauth`);
  - a URL on this host's loopback. Run no agent on that host: pao can't check it.

  A server reached over the network with only the credential is allowed, but is the weaker setup: a leaked credential reaches every agent's state. Also restrict the server's port to pao's host with a firewall. That alone doesn't count as the protection, since it can't tell pao from an agent on the same host.
- **What the server must do:**
  - check the handle against the pattern above, and refuse any other value;
  - keep each handle's state apart;
  - drop a handle's state on the retirement request.
- **Not yet:** `per_agent` is for an HTTP server. A local server started with `command` is refused.
- **Seeing an agent's browser.** Mark the server `view: true` as well, if it can show a person an agent's session, as a browser server shows its screen. At most one server is marked. `/pao browser <agent>` then sends you a fresh link to that agent's browser (ADR-0101):
  - pao asks the server with `POST` to `view` beside its URL (for `.../mcp`, `.../view`), with the agent's handle in `Pao-Agent` and the credential. The server answers `{"url": ..., "expires": <unix time>}`. A `404` means it has nothing to show for that agent.
  - The link is the server's. It works for a few minutes, for whoever has it, and pao keeps no copy. Ask again for a new one.
  - Only the operator may ask, and only for an agent of this node that you may address and that has used the server. Each of the other cases gets the same answer.
  - The link goes to your private chat with the bot, also when you ask in a group, with no link preview. The group is told nothing unless the link could not be sent to you, and then it is told that without the link. A link anywhere an agent reads can be opened by that agent until it expires.

## An agent's permission mode

Every action carries a danger level, and an agent runs in one of four modes, which decide what the gate does with an action by its level (ADR-0094, ADR-0105). The level is green (no risk), yellow (some risk) or red (outright dangerous). It is a property of any action: a shell command, by the program it runs; a tool, by its name, pao's own and an upstream server's included; an exec call, by the command it runs on its host.

| | green | yellow | red |
|---|---|---|---|
| **ask** | ask | ask | ask |
| **auto** | run | ask | ask |
| **skip** | run | run | ask |

- **ask**, the default: the action goes to the judge, if there is one, then to the operator, as it always has.
- **auto**, for an operator who is there: green runs unasked; yellow and red are asked.
- **skip**, for an operator who is away: green and yellow run unasked; red is asked, and denied once `ask_timeout` passes with no answer.
- **plan**: only a read runs. This is pao's gate, not a backend's own plan mode. Every other action of the agent's own, and pao's tools on files, are refused with the reason, even one an allow rule, a remembered "always", a task or its own working directory would let run. pao's other tools and its exec tool are gated by their level as in ask mode.

A deny rule and an ask rule come first, in every mode. Then a red action is put to you, in every mode, ahead of an allow rule, a remembered "always" and a task's standing authorization: you answer it for this once, nothing is remembered, and the same action is asked again next time. A green or yellow action goes through what it always has (an allow rule, a remembered "always", a task's standing authorization, the agent's own files, the grants of an exec call, a read), and the mode decides what is left. An "ask" in the table is ask mode's road: the judge, then you.

What is red and yellow is the node's to set, in named groups, each with a level (ADR-0106). An action no group names is green. Several groups may share a level.

pao ships these groups:

| group | level | names |
|---|---|---|
| `disk-destructive` | red | `mkfs` and `mkfs.*`, `wipefs`, `fdisk`, `sfdisk`, `parted`, `dd`, and `rm` with both `-r` (or `-R`, `--recursive`) and `-f` (`--force`), not `rm` alone |
| `power` | red | `shutdown`, `reboot`, `poweroff`, `halt` |
| `privilege` | red | `sudo`, `su`, `doas`, `pkexec` |
| `control-plane` | red | `pao.spawn`, `pao.kill`, `pao.create_operator_task`, `pao.promote_operator_task`, `pao.set_operator_trigger`, `pao.fire_trigger` |
| `public-writes` | yellow | nothing as shipped: the node's own tools that post publicly as you go here |
| `pao-writes` | yellow | `pao.route` and the task tools that create, promote, edit, cancel, comment on, accept or release a task |

Two things are classified outside the groups:
- Every upstream server's tool is yellow, unless its `risk` in the server's configuration is `read`, which makes it green. Only the node's own `risk` counts, not what the server says of its tool. A group naming the tool decides instead.
- pao's tools on files (`pao.copy_file`, `pao.move_file`, `pao.remove_file`) on a file the agent doesn't own are red, and no setting changes that. They run with pao's reach, outside the agent's confinement. On the agent's own files they run as before.

`gate.groups` changes them. Each group is loaded by its name: a group you write replaces the shipped group of that name, and a new name adds one. Nothing else changes; adding a group never removes another.

```yaml
gate:
  groups:
    privilege: {}            # removed: sudo and the rest are green, unless what they run is not
    power:
      level: yellow          # moved: asked under auto, run under skip
      commands: [shutdown, reboot, poweroff, halt]
    builds:
      level: yellow
      commands: [make, "cargo*"]
      tools: ["pao.notes__*"]
    force-push:
      level: red
      flagged:               # git only with --force or -f
        - command: git
          flags: [[--force, -f]]
      description: Rewrites a branch others may have built on.
    shared-notes:
      level: red
      description: Deletes a note others read too; it can't be brought back.
      matches:               # only the calls whose input matches
        - {tool: pao.notes__delete_note, match: '"folder":"shared"'}
```

A group names tools (by name or a pattern), programs (by name or a pattern, `mkfs.*`), and `flagged` programs, named only when they run with every option listed. Each entry of `flags` is one option in its spellings: `[[-r, -R, --recursive], [-f, --force]]` is `rm -rf`, `rm -r -f` and `rm --recursive --force`. A one-letter option counts among others (`-rf`); a long one counts whole. Nothing after `--` is an option. A group that names something needs a `level`: `green`, `yellow` or `red`. A group with nothing in it, or level `green`, removes the shipped group of its name. `matches` names a tool only for the calls whose input a regular expression matches, read as JSON with sorted keys, as a rule's `match` is.

A group may carry a `description`: what allowing what it names does, in plain words. A red group that names something must have one, and pao refuses to start without it; `pao config migrate <config>` gives one to each red group a configuration already had, a shipped group's own text where the group has a shipped name. Every shipped group has one, yellow ones included.

A line's level is the highest of every program it runs, including those it runs through `sudo`, `sh -c`, `ssh` and the wrappers pao follows. So with `privilege` removed, `sudo make install` is green, and `sudo rm -rf /srv` is still red, from `disk-destructive`. A wrapper never makes a red program green. The same groups decide a line run here and one sent over ssh, and an exec call.

A question about a yellow or red action starts with the description of every group naming it, not only the one that set its level: `sudo reboot` states both `privilege` and `power`. It says which group made an action red, so you can find it and change it.

Removing a group whose programs are shell commands leaves the confinement as the fence for them, or for a line sent over ssh, the remote account and its key. Removing `control-plane` leaves no fence at all: those are pao's own tools, run by pao outside any confinement, so whether an agent may spawn, kill or fire a trigger unasked is then only your judgment.

`gate.levels` and `gate.auto_floor`, the older settings, are still read: what they name is yellow (`gate.levels.yellow`) or red (`gate.levels.red`, `gate.auto_floor`) on top of the groups, as groups named after the setting.

Every question carries `gate.ask_timeout`: unanswered when it passes, it is denied, and the agent is told so and moves on. An answer after that does not bring the action back; let the agent try again. The default is `10m`. `0` waits a day, as long as pao lets a question wait: a backend gives the gate hook a finite time and lets the call through when the hook doesn't answer, so the wait is long, never endless.

Set the mode in the agent's file, or in a tag, so every agent carrying it shares it:

```yaml
# agents/notes.yaml
mode: auto

# pao.yaml
tags:
  look-only:
    mode: plan
```

A template or a recipe can't set a mode. When the agent's own mode and its tags' modes differ, the most restrictive one wins: plan, then ask, then auto, then skip. So adding a tag can only tighten an agent. Only the operator may give an agent a tag that carries auto or skip mode: a launcher other than the operator that spawns an agent with one, its recipe's tags included, is refused.

The operator sets an agent's own mode while it runs, temporary agents included, and it applies from the agent's next call. A question already pending stays as it was put.

- On the **Agents** page: the **Mode** on each agent. Auto and skip ask you to confirm first.
- From chat: `/pao mode <agent> [ask|auto|skip|plan]`. Without a mode it shows the current one.
- From the command line: `pao agent mode <agent> [ask|auto|skip|plan]`.
- Over the API: `GET` and `PUT /v1/agents/{name}/mode`, with `{"mode": "auto"}`.

A configured agent's file is rewritten with its comments kept, so a restart keeps the mode. A temporary agent's record is kept the same way, so a restart takes it back in the mode it was set to. An agent on another node is set on that node.

A temporary agent can be launched in a mode: **Mode** on the launch form of the **Agents** page or a recipe's page, `pao spawn --mode auto`, or `mode` in the spawn request. Only the operator launches one in auto or skip mode; an agent launching another may give ask or plan.

Each of these shows the mode set on the agent and the mode in effect. Where a tag makes them differ, it names the tag, for example "set to auto mode; in effect it is ask, from tag careful". A mode in its file saved from the UI applies to a stopped agent at once, and to a running one when it next stops. An edit by hand applies at pao's next start. The **Agents** page and `/pao agents` show a mode other than ask.

An agent in auto or skip mode has its shell lines run whether or not pao can resolve them: `python3 -I`, a variable, a substitution or a glob is not put to you for that. A line pao resolves takes the level of the programs it runs, including those it follows into `sudo`, `sh -c` and `ssh` and the wrappers around them. A line pao can't resolve is never raised to yellow; it is only checked for red program names, each word before its first `ssh` as run here and each word after it as sent to another host. So `eval "$X"; mkfs.ext4 /dev/sdb` and `eval "$X"; ssh web1 sudo reboot` are asked. A flagged program, `rm -rf` among them, is red only in a line pao resolves: in a line it can't, pao reads words, not arguments.

The level is a seatbelt against the agent's mistakes, not a fence: it reads the text of a line, and an agent steered by what it reads can hide a red command in a line that reads green. Nor can it see a command that reaches a host on stdin (`ssh host sh < script`, a heredoc), or a script copied over and then run by its name.

An action auto or skip mode lets through is marked `mode`, never `operator`, so it never counts as the operator's answer.

The confinement is the fence. An agent in auto or skip mode runs confined, as a task-agent does: its network is its own proxy's, passing its backend's model host and the hosts its profile names, and pao's state is hidden from it. On top of that it sees none of pao's home but what it needs to run:
- its working directory and its inbox;
- what its backend keeps in that home (for Claude Code, `~/.claude` and `~/.claude.json`);
- read-only: the `pao` binary its gate hook runs, the program its profile starts, its backend's user settings, and its backend's directory in its working directory (`.claude`, made at its start if there is none). A setting there could turn the gate hook off, so it can't be changed from inside.

Everything else in pao's home is absent: dotfiles, `~/.ssh` (but see below), `~/.config` and the rest. So an agent in auto or skip mode has no `~/.gitconfig`, and nothing reaches the network but through its proxy. A working directory that holds pao's home is refused.

Inside the confinement, only pao's own user is mapped, so host root is not: `sudo` and any other setuid-root program run without privilege, whatever the node's sudoers says. The groups pao's user is in are kept, though, so a group that is root by another road (`disk`, `lxd`, `libvirt`, or `docker` where its socket is reachable) would be root for the agent too. Don't give pao's user such a group.

Auto and skip are in effect only for a session that started confined. Where the node can't confine (no unprivileged user namespaces), or an agent is put in auto or skip mode while it runs, it is asked as in ask mode until it is started confined. `/pao mode`, `pao agent mode` and the **Agents** page say so: "not started confined, so it asks until it is". A pao restart takes a confined agent back with its proxy served again where it was.

### An agent's own ssh

An agent in auto or skip mode can run `ssh` itself, to the hosts its tags name (ADR-0104). Give the node a key for it, and name hosts on a tag:

```yaml
secrets:
  - {name: agent-ssh, file: /etc/pao/agent-ssh-key}

ssh:
  key: agent-ssh
  known_hosts: |
    192.168.1.9 ssh-ed25519 AAAA...

tags:
  homelab:
    ssh: [192.168.1.9, "nas.lan:2222"]
```

- `ssh.key` names a secret holding a private key, which is no other credential: not an exec host's key, not injected. pao holds it in memory and serves it to each agent on an agent socket, which only signs. The key itself is never in the agent's view. Authorize its public key on the hosts, for the user the agent should log in as.
- `ssh.known_hosts` are the host keys the agent's ssh trusts, beside every exec host's under `hosts`. A host with no line here is not reached: the first key a host offers is never trusted. For a port other than 22, write the line as `[address]:port`.
- A tag's `ssh` lists hosts by address, `address` or `address:port` (22 by default). It is apart from the tag's `exec` hosts, so an exec tag doesn't widen to a shell.

Inside its view the agent's `~/.ssh` is pao's, read-only: a configuration that sends every host through the agent's proxy, the host keys, and the agent socket. A host one of its tags names is reached unasked. A host on port 22 that no tag names is put to you once, naming the agent and the host. An allow holds for that agent and that host for 30 minutes, in memory only. A deny, or no answer in time, refuses it, and the next try asks again. Any other port is refused.

Once the agent is on a host, what it does there is the remote user's to bound: scope the key's account. What a line sends to a host that would destroy it or raise privilege is red, and put to you in every mode (ADR-0105).

### A tag's folders

A tag can carry folders, which every confined agent carrying it sees (ADR-0112). A durable folder, such as a clone or a shared data directory, belongs to the tag, so the agents that use it can come and go:

```yaml
tags:
  data-rw:
    mounts:
      - {folder: /srv/data, mode: rw}
  data-ro:
    mounts:
      - {folder: /srv/data, mode: ro}
      - {folder: /srv/reference, mode: ro}
```

- **Only a confined agent:** a folder is put into the agent's own view, which only a confined agent has: a task's one-off, or an agent in auto or skip mode on a node that can confine. An agent that would run unconfined does not start while it carries a tag with mounts, and the error names the tag. An unconfined agent already sees the node's whole filesystem as the node user, so neither a mode nor a single writer could hold for it.
- **What a confined agent sees:** every folder any tag mounts is hidden from every confined agent, and an agent carrying a tag that names one sees it at its own path, read-write or read-only as the tag says. An agent whose tags name a folder more than once gets it read-write if any of them says so.
- **One writer at a time:** a folder is held read-write by one agent at a time. An agent that would hold it read-write while another does, or that would hold it read-write alone while another holds it read-write at all, does not start, and the error names who holds it. Readers are never held back. `concurrent: true` on a read-write mount lets agents share it read-write, for as long as every tag that mounts it read-write allows that. Two agents writing the same folder, a git working tree above all, can corrupt it or lose writes; that is on the operator and the agents that share it.
- **A tag taken away:** when an agent no longer carries a tag, pao takes its folder back at once, in the agent's own view while it runs: unmounted where no tag it still carries names it, made read-only where one gives it only so. If that cannot be done, the agent is stopped and each operator is told. A folder a tag it gains names is mounted at its next start.
- **Where a folder may be:** `folder` is an absolute path. It may not hold, or be inside, one of pao's own places: its state directory, its config file's directory, its templates and agents directories, or a secret's file. The config is refused at load if it does.
- **Harvest:** a tag's folder sits at its own path, never inside an agent's working directory, so a one-off's harvest never collects it.

#### A memory folder

A mount may also hold the memory of every agent that carries its tag (ADR-0116). `memory` names a folder within the mount, relative to it (`.` is the mount itself):

```yaml
tags:
  reviewer:
    mounts:
      - {folder: /srv/reviewer, mode: rw, memory: memory}
```

An agent carrying `reviewer` keeps its memory in `/srv/reviewer/memory`, so what it learns outlives each disposable one-off. This is the backend's own auto-memory, relocated: for Claude Code, pao sets `autoMemoryDirectory` (and turns auto-memory on) in the settings it passes the agent, beside its status line and hooks, leaving the operator's own settings as they are. Another backend's memory is not relocated. pao's memory driver is not involved.

- **Read-write only:** memory is read and written, so `memory` on an `ro` mount is refused at load. It must stay inside its mount: an absolute path, a `..`, or a link that leads out of the mount is refused at load.
- **One memory folder per agent:** a tag names one at most, and an agent takes one at most. Two memory-naming tags on one agent are refused wherever its tags are put together: at load for an agent's own and its template's tags, and for a recipe's; at spawn, with a spawn's extra tags, refused with the reason; at a task's dispatch, where the one-off is refused and the task waits, its log saying why; at `pao agent tags --add`, refused with the reason; and at every start. Carry one of them only.
- **Confined only, as every mount:** an agent that would run unconfined does not start while it carries a memory tag, as for any tag with mounts.
- **Writers:** a memory folder follows the mount's write rules: one agent at a time unless the mount is `concurrent`, in which case several agents write one memory folder at once, at the risk that brings.
- **A memory tag taken away:** the folder is unmounted at once, so the running session would write its memory to a path that is no longer the mount. pao restarts that agent's session, a temporary agent's too, in the working directory it has, and the new session's memory follows the tags it carries now. A task's one-off is not restarted, since a new session would not hold its task: its run is paused, the one-off removed, and you and the task's owner are told; resume the task to dispatch it again.

## Attaching to an agent's terminal

`pao attach <agent>` puts your terminal on the agent's own, on this node, without needing to know pao's tmux socket or session names. Detach with tmux's detach key (`C-b d` by default) and the agent keeps running. `--read-only` (`-r`) shows the terminal without letting you type into it. It needs the same access as starting or stopping the agent, works for configured and temporary agents alike, and must run as the node's own user, since that user's tmux server holds the sessions. An agent on another node is attached to on that node itself; `pao watch` follows it read-only from the master.

> **This is an operator's debugging tool.** Typing into the pane is acting as the agent's terminal user: what you type reaches the agent the way a person at its keyboard would, not as a chat message or `pao message`, so it carries no sender and goes around their attribution. The gate still decides every tool call the agent then makes, since its hook runs whoever wrote the prompt. Use `--read-only` to look without that risk.

## The management UI

pao serves its management UI at `/ui` on the same address as its API, `listen` in `pao.yaml`, which is on localhost by default: `http://127.0.0.1:7744/ui/` unless you changed it. Sign in with the node's operator token, the one in the variable `token_env` names. The sign-in lasts 12 hours, or until you sign out or pao restarts.

The top bar holds what you do day to day: **Agents**, **People**, **Conversations**, **Tasks**, **Approvals** (with the number of questions waiting) and **Live**. Everything else, the pages that show pao's own records as stored, is under **Advanced**, where each is described in a line (ADR-0076). On a phone the bar folds into a menu. The sun and moon button switches between the light and dark themes; without a choice, the page follows the system's, and the choice is remembered in that browser only.

The Node page, **This node** under Advanced, lists each backend in use, with the templates that run it and the account each defaults to, the recipes that spawn onto it, and every agent on it: its state, where it comes from (its template, its recipe, or the node hosting it) and the account it draws on. A template that would not load is left out there; the Profiles page shows it with why. A template's model is part of its start-up command, shown on the template's page.

The Node page's **Restart pao** stops pao gracefully and starts it again in the same process, with the environment it was started with, so a service manager sees nothing. Agents keep running and are taken back. Restarting applies configuration pao reads only at start, and picks up a new pao binary at the same path. Everyone signs in again afterwards.

The **Agents** page is where you start. Each agent is a short card: its name, whether it is running, the tags it carries as coloured chips, and its actions. A tag is the same colour wherever it appears, and its chip is marked ✕ when a deny rule or its exec block refuses something it gives and ? when something it gives is asked, by a node rule or one of its red or yellow groups, so a restriction is never hidden. Clicking a chip opens what the tag gives, every part folded until opened: its tools by the server they come from, with which run without asking; for an exec tag, its hosts with the commands its rules allow and every command they refuse; its skills; its danger groups, each with its level, its description and what it names; and every deny and ask rule from the node's policy file on what it gives, with the pattern each matches. Rules on tools no tag gives, such as an agent's own shell, are on the Approvals and People pages. The page also starts, stops and restarts configured agents, spawns a temporary agent from a recipe, and kills one, harvesting it first. **End without collect** kills one with nothing kept, for an agent that only looked things up: its working directory is removed with no harvest. It is the operator's alone to ask, at `pao kill --no-collect` and `/pao kill <name> --no-collect` too; an agent ending another through `kill_agent` always harvests it (ADR-0092). Each is the same operation as `pao agent`, `pao spawn` and `pao kill`, under the same checks: the operator holds every tag, so it may spawn from any recipe, with any tags added, here as at the command line. It reaches an agent it launched while that agent exists, with no grant (ADR-0078), and a launch onto a chat channel answers there too (ADR-0079). **Edit tags** changes the tags an agent carries, as `pao agent tags` does: the change applies from the agent's next call, a configured agent's file is rewritten so it stays after a restart, and a task it runs that needs a tag taken away is paused.

The **Approvals** page lists the questions the gate is waiting on, oldest first, and answers them: allow once, always allow, or deny with a reason the agent reads. A question answered in chat leaves the list too. Below the questions, **Allowed without asking** lists the remembered approvals, what each "always" answer allows: the tool, with the input or the command it allows. **Take back** removes one, so the next such call is asked again. It writes the policy file first, as remembering does. Only those approvals are taken back there. **Always asked, or never allowed** then lists every deny and ask rule in the node's policy file, with the pattern each matches; they are changed where they are set, not on this page. The commands a tag's `exec` block refuses are listed with them on the People page.

The **Tasks** page has three tabs. **Open** shows each open task as a short card: its title, where it stands, its tags as chips, and badges for one holding text an agent wrote that you have not accepted (linking to the task to read and accept it) or one that asks before every action; those that need you, stuck, failed, paused or not accepted, come first. **Schedules** lists every trigger on one line: those that start on their own (a time, or a call from another system) with when, the task they make or the reminder they send, its tags, and Resume for a paused one; and those started **by hand**, the templates with a note box and any reminder, each with **Start**, which fires it, as `pao triggers fire` does. **Ended** shows the tasks that are over. "New schedule" opens a new trigger. A task's page shows the task with its log, and a trigger's page shows the trigger with its log, starts it now, gives a call trigger a new key, accepts one an agent set, and removes it. The page also creates a task, and cancels one with a reason. On a task that is not over, **Add a note** adds a comment, which goes into the log and to the assignee; **Change it** edits the title, what to do, when it is done and how, keeping the earlier text in the log; and **Take it back** releases it from its assignee, with a reason, to be handed out afresh (ADR-0072). These are `pao tasks list`, `show`, `create`, `cancel`, `comment`, `edit` and `release`, under the same checks: the operator holds every tag, so a task may carry any, and a secret it names must be configured.

The **Conversations** page has three tabs. **Conversations** shows each channel as a short card: its name, whether it is a private chat or a group, how many messages it turned away, the person it belongs to (marked when pao does not know them yet, since it acts on nothing until they are added), and the agent that answers it, chosen in place, with that agent's tags as chips; an agent answers one conversation, so choosing it for another moves it. Unfolding a card shows where it is (the chat, and the connection it is carried on), what happens to a message there, where it is set, and the senders it turned away. The page adds, changes and removes the conversations in the file pao manages, giving a one-time token for a new or moved conversation, which its owner posts there as `/claim <token>` to show it is theirs (they must be registered with the bot first; in a group whose bot sees only commands addressed to it, they post `/claim@<bot> <token>`); the conversation is saved when they do, and only then; those in `pao.yaml` are changed there, and with `managed: none` nothing is changed here. **Turned away** lists every message pao did not act on, by sender, with where, why and how often, and links to the full record with what they wrote. **Connections** lists every provider and whether its credential can be read, never the credential itself.

The **Output routing** page (`#/bindings`, under Advanced) has two tabs. **Output** lists each binding on one line, the agent and where its output goes, the level of its replies (the node's own unless one was given), and a badge when it sends its errors instead, or is shown under another name. A binding set while pao runs has Remove; one set in the configuration file is marked and changed there. **Add a binding** picks the agent and where it goes, the local channel, a group or topic, or a person privately, with the rest under More options. A binding is not changed in place: remove it and add it again. **Defaults** lists each chat channel and group with its default agent, set or cleared in place. These are the same operations as `pao bindings` and `pao channel default`, under the same checks.

The **People** page has three tabs. **People** shows each person as a short card: their name, whether they act as the operator, whether they have a chat account or an open invitation, and the tags they can give as chips, each opening what the tag gives. Unfolding a card shows their chat accounts (each removed with ✕), open invitations (each revoked in place), where their questions go, the conversations they own, and their skills directory, with **Add account** (a sender id on a connection) and **Invite** (the code is shown once; they send `/register` and it to the bot, and it works once, for the node's default time or the hours you give). **Edit** lets them act as the operator or stops it after a confirmation, sets where their questions go (their private chat or a conversation they own), the tags they can give, and their own skills directory; **Remove** removes them with their chat accounts. **Access** lists what you, the operator, and each agent can reach, one line per grant with the tag as a chip and the agents carrying it, each taken away in place; **Give access** gives the operator or an agent more to reach, by tag or by name, and the grants as stored are under a fold. **Rules** lists every rule everyone is held to, one line each with whether it denies or asks, the tool, and where it is set: each deny and ask rule from the node's policy file, and the commands each command-running tag refuses. The pattern a rule matches is shown when its line is unfolded.

The **Live** page follows an agent's output as it comes, the recent past first, at a level you pick: what it says (level 1), and what it does (2, tool calls), and what comes back and its thinking (3, tool results and reasoning), or everything (4), unless the agent's profile maps its output to levels of its own. It is the same view as `pao watch`. Watching changes nothing for the agent or anyone else, and stopping, or leaving the page, ends it. Each agent on the Agents page has a Watch live link.

The **Tags** page lists every tag: those defined under `tags:` and those defined nowhere, which carry nothing, marked empty. For each tool a tag carries it shows the MCP server it comes from, or that it is pao's exec tool, how the gate reads a call of it (its risk, or unclassified, so asked), and the tag's danger groups naming it. It lists the tag's danger groups, each with its level, what that means for a call, its description and what it names. It lists the skills the tag carries with their descriptions from the node's skills source, marking one the source does not list and saying why when the source cannot be read. It marks a tag in `unattended_tags`. With each it lists the agents and recipes carrying it, the people who carry it, the grants that name it (the operator holds every tag, so its own are not listed), and the open tasks that need it. It is read-only; tags are defined in the configuration.

The **Harvests** page lists what killed temporary agents left behind, grouped by recipe. Within a recipe, each harvest sits under the one its run was seeded from, so a chain of runs reads as a tree. A filter narrows the list by agent, recipe, tag, label or id. A harvest is marked when it is incomplete, when the operator changed it, and when it is from before pao recorded what a run was seeded from ("seed not recorded"). Each one opens to its id, agent, tags and origin, and can be deleted from the list.

A harvest's own page shows its files by top directory, what was not copied, and the operator's changes since its run. A small text file, up to 1 MiB, opens on the page as plain text. Anything else downloads, as a harvested file is the agent's own content and the node never serves one as a page. The operator may also change a harvest (ADR-0095):
- **Add a file**, at a path the harvest has no file at. A file is never replaced or edited in place, and the store's limits on files and bytes apply.
- **Delete a file.**
- **Name it**, with a label of up to 100 characters. Its id stays, as seeds name it by its id.

Each change is recorded on the harvest with when it was made, and an added file is marked as the operator's. **Launch from this** starts a temporary agent from the harvest, in the Agents page's launch form. A harvest held by another node is read here but changed only on its own node, and its seed, label and changes are not shown here. A launch can continue a harvest of its recipe, from its spawn form. The **Rejected** page is the record of inbound messages pao did not act on, most recent first. It is read-only, and a payload is a stranger's text, shown as text.

The **Skills** page shows each local agent's skills: the ones its tags carry, each marked as coming from its user's own source or the node's, those in neither, what was last delivered to it while it runs, and what you were last told about its skills. A running agent whose last delivery differs from what it resolves to now (a skill added or removed, or a skill's description or file changed) is marked as having an update pending. pao delivers again within a minute. Right after pao starts, a running agent it took back shows nothing delivered until that first refresh. The page also lists the node's skills source and each person's, with every skill's file, its description and the tags that carry it, or why the source does not read. It reads the sources when it loads, and **Read again** reads them afresh. It is read-only.

The **Recipes** page lists the recipes a temporary agent can be spawned from, with each one's backend, tags and description. A recipe's own page shows its file in the recipes directory, the backend and account its agents run on, its startup command as written, with `{name}`, `{workdir}` and `{tools}` unexpanded, and where its transcript is. It shows what a spawn carries: the recipe's tool set, and each of its tags with the tools and skills that tag's bundle gives, or that no bundle is configured for it. A spawn may add tags its requester holds. It shows where the working directory comes from, a git clone with its ref or the names of the files pushed into it, and the temporary agents on this node spawned from it now. Its spawn form can start the agent from one of the recipe's harvests instead. A user or password written into a clone URL is not shown, and neither are the pushed files' contents. Recipes are read afresh each time the page loads, as on every spawn. If one recipe file is bad, none load, and the page shows why. A recipe's page spawns a temporary agent from it, as the Agents page does; the recipe itself is changed in its file.

The **Nodes** page shows the mesh this node is part of: this node's id, role, address and key fingerprint, and who it takes as master at which epoch. For each other node in the mesh document it shows whether it is up and when its last heartbeat came, its role, its address and key fingerprint, and a warning when it follows a different master. On the master it also shows how many of each node's agents the directory holds, and any agent left out of the directory because another agent holds its name. **Read again** reads it afresh. A node that is not part of a mesh says so. It is read-only; the mesh is set by `mesh_file`, `mesh_listen` and `mesh_key`.

The UI acts as the operator, so keep it on localhost. To reach it from another machine, forward the port over SSH (`ssh -L 7744:127.0.0.1:7744 <host>`) rather than binding `listen` to a public address.

### Templates and agents

A profile is a template, never an agent (ADR-0065). A template, a file in `profiles_dir` named by its file, holds how to run a backend: the backend, its start-up command and model, the ready pattern, the transcript format, the tools turned off, the inherited environment, egress and a default account. An agent is a file in `agents_dir` (default `agents`, beside the config) that names one template and holds what is its own: its name, its tags, its working directory and transcript path, its `user`, its log channel, message prefix, budget and levels, and an account if it differs from the template's.

```yaml
# profiles/claude-code-sonnet.yaml: a template
backend: claude-code
inherit: []
startup:
  command: claude --model sonnet
  ready_pattern: 'for shortcuts|bypass permissions|Try "'
  ready_timeout: 60s
transcript:
  format: claude-code
```

```yaml
# agents/notes.yaml: an agent
name: notes
profile: claude-code-sonnet
user: alice
tags: [home, alice]
workdir: /srv/agents/notes
transcript:
  path: /home/pao/.claude/projects/-srv-agents-notes
```

Several agents can run on one template. To vary a template, copy it under a new name.

A template can also say how its backend gets past a question it stops at while it starts, where no one is at the terminal to answer. pao answers the questions its adapter knows by itself, such as Claude Code's whether to trust the working directory. A template adds the ones its backend asks beyond those. Claude Code's first-run theme picker, for one:

```yaml
prompts:
  - about: choose the theme          # named in the log when it is answered
    match: Choose the text style that looks best with your terminal
    keys: [Enter]                    # the highlighted choice, "Auto (match terminal)"
    tries: 2                         # sent again if the question is still shown a moment later
```

`match` is a regular expression over the agent's screen. `keys` are what answer it, in order: named keys (`Enter`, `Escape`, `Tab`, `Space`, the arrows, `Home`, `End`, `PageUp`, `PageDown`) or single letters and digits, never a line of text. A question is answered only for an agent the operator configured or one spawned from a recipe, and only while it starts.

A menu no prompt answers is put to you instead, if the template says how its backend's menus look:

```yaml
blocking: '(?m)^\s*❯ '   # Claude Code marks the highlighted option with ❯
```

While the agent starts, a screen that matches `blocking`, isn't ready and matches no prompt is sent to you on the agent's channels and listed at `GET /v1/prompts`. You see the foot of the screen, quoted as it is, and pao's reading of the menu: each option with the keys that would choose it, worked out from where it sits relative to the highlighted one (`sends: Down Down Enter`), never from what the screen says. Answer with `/pao choose <question> <number>`, `leave` (send nothing; the agent stays not ready) or `stop` (end the agent), or with the buttons. Before sending, pao looks at the screen again: if the menu has changed or its highlight moved, nothing is sent and you're told, and the menu on screen now is asked about next. A question nobody answers expires when the agent's ready timeout runs out.

The same holds once the agent is running. An agent that has gone quiet, with no message to it and no line in its transcript for 30 seconds, has its screen looked at every 5 seconds. If it matches `blocking` and pao can read one menu from it, you're asked the same way. A menu is asked about once while it stays on screen, and again if it goes and comes back. While running, a screen pao can't read a menu from isn't asked about, since the agent's own input line is the likelier match. Claude Code draws that line as `❯` and a no-break space, so the pattern above doesn't match it. Nor is a menu with the agent's `ready_pattern` matching below it: the agent has gone on past it, so it's a menu already answered that is still on screen. Choosing `stop` there stops the agent, as `pao agent stop` would.

The screen is the agent's own output and can be made to look like a menu. That's why pao only shows it and never answers it by itself, and why the keys it sends are only arrows and Enter.

### Compacting an agent

An agent's context fills until its backend compacts it on its own, at the moment the window is full, perhaps mid-work and with nothing written down first. pao can do it earlier, when the agent is idle, after asking it to write out what it will need (ADR-0069). The template says how its backend is compacted and how its context is read:

```yaml
# in a template
compact:
  reader: claude-code   # reads the transcript pao already follows
  window: 200000        # the context size in tokens, for the model and tier this template runs
  command: /compact     # what pao types into the session
```

The window is not read from the backend, so set it to what the template's model and account really have. A wrong window misreads the usage by the same factor. The reader takes the most recent assistant turn's input, cache-creation and cache-read tokens as the context in use.

Each agent that should be compacted carries its own policy:

```yaml
# in an agent, or at a recipe's top level
compact_policy:
  ok: 60      # % of the window: from here, compacting an idle agent is welcome
  must: 85    # % of the window: compacting is due, idle or not
  prep: Write what you are doing and what you need next to NOTES.md.
```

`ok` must be below `must`, and `must` at most 100. `prep` is optional. An agent with no policy is never compacted by pao. A policy on an agent whose template has no `compact` is refused when it is loaded or saved.

pao reads the usage at each assistant turn. From `ok` up, it compacts the agent once it is idle: its last turn has ended and nothing has reached it or come from it for a minute. At `must`, it compacts whether or not the agent is idle. Either way it waits while a gate question or a menu question about the agent is open, or its screen matches `blocking`, since what it typed would land there.

A compaction goes in a fixed order:
1. If there is a `prep`, pao sends it as its own labelled notice, as it sends a task notice, and waits up to 10 minutes for that turn to end. If the turn hasn't ended by then, an ok-zone compaction is dropped until the next idle moment, and a must-limit one goes on.
2. pao types `command`. Until the backend records its compaction, or the usage falls below `ok`, messages to the agent are held and delivered afterwards, in order.

Before each thing it sends, pao checks again for open questions and a blocked screen, and sends nothing if either is there.

Each compaction is a line in the node's log and in the agent's output at the log level, marked `[pao]: ` as pao's words rather than the agent's, with what started it, whether a prep turn ran, and the usage before and after. A compaction not seen within 5 minutes is told to you once, and the agent is not tried again until its usage moves, so a backend that doesn't compact is not sent the command over and over.

Set `must` below the point where the backend compacts on its own, or it never fires. The command and the prompt only ever come from these files, never from the agent or its screen.

A node whose `profiles_dir` still holds a profile written the old way, an agent and its template in one file, refuses to start and says so. Convert such files once with `pao config migrate /path/to/pao.yaml`. It splits each one into a template, named after the agent, and an agent file, keeping every setting and its comments, and leaves the original beside it as `<file>.pre-0065`. Templates that came out alike can be merged by hand afterwards.

### Skills

A tag can carry skills: instruction files written for the tools it carries, which its agents read when the work calls for them (ADR-0070). Skills live in a source, a directory on the node with an `index.yaml` at its root:

```yaml
# /srv/skills/index.yaml
skills:
  - name: lights            # lowercase letters, digits and hyphens
    file: lights.md         # inside the source, a regular file, never a link
    description: Turning lights on and off; read before any light call.
```

A description is one line, at most 300 bytes, with no `<!--` or `-->`. An index that breaks any rule is refused whole.

There are two layers of source. The node's own is the base:

```yaml
# pao.yaml
skills: /srv/skills          # relative paths are resolved against this file
tags:
  ha:
    tools: [ha__HassTurnOn, ha__HassTurnOff]
    skills: [lights]
```

A person may also keep their own, which is looked up first for their agents:

```sh
pao identity skills alice /home/alice/skills   # set it; refused unless its index reads as valid
pao identity skills alice                      # remove it: alice's agents use the node's alone
```

Each skill name a tag carries is looked up for the agent carrying it: in its user's source, and where it isn't there, in the node's. An agent whose user keeps no source uses the node's alone. So a person overrides one of the node's skills by keeping one of the same name, and inherits the rest.

The template names the file its backend reads as instructions at the start of a session, where an agent's skills are listed:

```yaml
# in a template
instructions: CLAUDE.md
```

An agent whose tags carry skills on a template with no `instructions` is refused when it is loaded, saved or spawned. So is a skill in neither source it looks in, when the agent is saved in the UI, a recipe is loaded for a spawn, or `pao config check` runs. `pao config check` loads every recipe as a spawn would and refuses one that names an account the node doesn't have. It looks only in the node's source, since a person's source is on their record in the running node, so it checks agents with a user only as far as the node's source reading as valid. A node starting doesn't refuse an agent for a missing skill or a broken index: it logs each one and starts. A source is a directory edited outside pao, and a change made while the node was down shouldn't keep it down.

Each time an agent starts, before its backend does, pao delivers its skills into its working directory:

- it copies each skill's file to `.pao/skills/<name>` (keeping the file's extension). pao owns that directory: anything else put there is removed, and a copy edited by hand is put back;
- it lists them, in order of name, in a block of the instructions file between two lines it alone writes:

```markdown
<!-- pao:skills:begin -->
<!-- Written by pao from this agent's tags. Edits inside this block are replaced. -->

You have these skills. When a skill's description fits the work at hand, read its file before you start.

- `lights` (.pao/skills/lights.md): Turning lights on and off; read before any light call.

<!-- pao:skills:end -->
```

The rest of the file is never changed. The first time, the block is added at the end after a blank line, and the file is created if there is none. After that it is replaced where it is, and written only when it would change. An agent whose tags carry no skills has the block, the blank line before it and `.pao/skills/` taken away. If the file holds the two lines in any other arrangement (one without the other, two of either, the closing one first), pao leaves the file alone, still updates `.pao/skills/`, and tells you. A link where `.pao`, `.pao/skills` or the instructions file would be is never followed. pao tells you, and doesn't write there.

A skill in neither source is left out and you're told. A source whose index doesn't read leaves the agent's skills exactly as they were, since pao can't tell which source each name is now in, and you're told. Neither keeps the agent from starting.

While an agent runs, pao delivers its skills again every minute, and at once when its tags are changed, so an edit to a source or a tag change reaches it without a restart. A skill that leaves your source but is in the node's switches to the node's. When what a running agent has changes, it gets one notice from pao, such as:

```
Your skills changed (added: water; updated: shelve). The list in CLAUDE.md is current; read a skill's file again before you use it.
```

A skill's file or description changing counts as updated. Nothing is sent when nothing changed, and an agent starting gets no notice, since its session reads the list fresh. Each problem is told to you once while the agent runs, and again only if it changes, comes back after it was gone, or the agent is started again. A removed skill's file and line are gone, so the agent can't open it again, but what it already read stays in its context until it compacts or restarts.

A working directory under version control shows the block and `.pao/` as changes. Ignore `.pao/` there if you like, or name an instructions file the repository ignores. pao doesn't edit ignore files.

### Recipes

A recipe, which temporary agents and one-offs are spawned from, is a template that also says where a spawned agent's working directory comes from (ADR-0065 point 7). It stays one file, so a set of recipes pulled from git carries everything it needs. Its `profile:` is a template, held to the same rules: nothing of any one agent's own. What each spawned agent carries goes at the recipe's top level:

```yaml
# recipes/researcher.yaml
name: researcher
description: reads and reports
tags: [research]            # every agent spawned from it carries these
profile:                    # the template
  backend: claude-code
  startup:
    command: "claude --model sonnet --allowedTools {tools}"
    ready_pattern: 'for shortcuts'
    ready_timeout: 60s
  transcript:
    format: claude-code
workdir:
  files:
    README.md: hello
tools: [Read, Grep]
```

Besides `tags`, the top level takes `levels`, `budget`, `message_prefix`, `compact_policy`, `transcript.path` (which may use `{name}`, `{workdir}` and `{tools}`), and an `account` that overrides the template's. A recipe that still sets one of these inside `profile:` is refused at start. `pao config migrate` moves them up, recipe by recipe, keeping comments, and leaves each original beside it as `<file>.pre-0065`. For a set pulled from git, change the set's repository too, or the next pull brings the old form back.

#### Continuing a harvest

A launch from a recipe can continue a harvest of it, instead of starting from the recipe's source (ADR-0089). The harvest becomes the new agent's working directory, as the last run left it, `.git` included, and pao writes a block into the agent's instructions file saying which harvest it continues, of which agent, and from when.
- **Choosing it:** `pao spawn <recipe> --seed <harvest>`, or `--seed latest` for the newest complete harvest of the recipe; `/pao spawn <recipe> [name] --seed <harvest|latest>` in chat; `seed` on the `spawn_agent` tool. On the Agents page and a recipe's page, **Starts from** lists the recipe's harvests, newest first, with the latest complete one chosen and a fresh directory one choice away. Without a seed, a launch starts fresh, as before.
- **Which harvests:** those of agents spawned from the recipe. A harvest records its recipe; one from before it did counts when its agent's name was generated from the recipe (`<recipe>-` and six hex digits). `pao harvests list --recipe <name>` lists them.
- **Any harvest, for the operator:** the operator may seed a launch from any harvest it may read, of another recipe or of none (ADR-0096). **Launch from this** on a harvest's page opens the Agents page's launch form with that harvest chosen; you pick the recipe, the name and the channel. The recipe decides how the agent runs, its tags and its account; the harvest gives only the files. Those files come with whatever they hold, a `.env` or a token a run left included, so choosing a recipe for another recipe's harvest is choosing what may read them. The note in the agent's instructions file says which recipe the harvest was a run of, or that it records none.
- **What's refused:** a harvest only in part; one the launcher may not read, which is not found; and, for an agent's launch, one not of its recipe's lineage. So is a seed for a recipe whose template has no `instructions` file, since the agent couldn't be told, and a seed for a launch on another node.
- **What isn't made:** the recipe's git clone or pushed files. A git working directory can still pull; a change to a recipe's pushed files reaches the next fresh launch.
- **What it records:** the harvest the new agent leaves names the one it was seeded from, and one from a fresh launch says so.
- **A changed harvest:** a seed restores a harvest as it stands, with the operator's changes. The note in the agent's instructions file then says it was changed since its run, when it was last changed, and which files were added and deleted.

An agent may seed its own launch, with a harvest it may read; the gate is shown which. A task's one-off always starts fresh.

#### Checking out a ref

A launch from a recipe with a `git:` source can check out another ref of that repository in place of the recipe's own `ref`, for example a pull request's head to review it. The ref can be:
- a branch or a tag;
- a commit;
- any ref the remote serves, such as `pull/<n>/head`, which also covers a pull request from a fork.

pao fetches that ref alone, shallow, into an empty repository, and checks it out detached. The repository is still the recipe's; only the ref is the launch's.

A recipe's `git:` can also set `dir:`, the directory inside the working directory the repository goes in, with or without a checkout:

```yaml
workdir:
  git:
    url: https://example.com/acme/app.git
    dir: repo        # the clone is <workdir>/repo; the top is the agent's own
```

The working directory's top then holds only the agent's own files, the instructions file pao writes among them, apart from the repository's own. A checkout needs one. A `dir` must be a clean path inside the working directory, and none of its parts may be hidden (`.pao`, `.git`, `.claude`).
- **Choosing it:** `pao spawn <recipe> --checkout pull/7/head`, or `checkout` in the spawn request. On a task it is an attachment: `pao tasks create --checkout pull/7/head`, `attachments.checkout` in the API, or `checkout` on `create_task`.
- **A task with a checkout** runs only on a one-off started for it, never on a running agent, since a running agent's working directory isn't at that ref. Only a recipe with a git source can start one. Where none can, the task waits and its log says why.
- **What's refused:**
  - a checkout that isn't a plain ref: one that starts with `-`, or holds `:`, `+`, `..`, `^`, `~`, `*` or a space;
  - a checkout with a seed, since the seed replaces the source;
  - a checkout for a recipe with no git source, or one that sets no `dir`, since a checkout is routinely someone else's change and never lands over the working directory's own files;
  - a checkout for a launch on another node.
- **What it records:** the agent's record and its harvest name the ref it checked out. The end of a task's one-off still harvests it, as for any one-off. For a review that is small, and the review itself is on the code host.
- **Who may:** whoever may launch from the recipe, or create the task; the gate is shown an agent's checkout. A ref of a private repository is fetched with the same access the recipe's clone has.

### Agents in the UI

The UI's Profiles page lists every agent file in `agents_dir`, with the template it runs on, and what the node does with it:
- **Loaded:** the node runs the profile as written.
- **Restart to apply:** it was saved while its agent ran. The agent keeps the profile it started with until it's restarted, which the page offers.
- **Not applied:** the file was changed outside pao since the node started. Saving it from the UI applies it.
- **Invalid:** the node wouldn't load it. The page shows why.

An agent is edited as the text of its file, so comments and layout stay as you wrote them. A save is checked exactly as loading the configuration checks it, resolved over its template, and refused if it wouldn't load. A saved agent applies without restarting pao: a new one is added at once, a stopped agent takes its new file at once, and a running agent takes it when it's restarted. An agent keeps its name; a new name is a new agent.

The page also lists the templates, each with the backend it runs or why it wouldn't load, and shows each one's text read-only. Templates are edited as files. The node reads them when it starts, so a change to one applies when pao restarts, or to one agent when its file is saved again from the UI.

"New agent" asks for a name, a working directory, a template and tags, and fills in a starting agent file for you to read and change before it's created, belonging to the node's `owner`. Only templates whose backend tells where a new agent's transcripts go are offered, and the node's only one is chosen for you. A model belongs to a template, so it is not asked for: pick the template that runs the model you want.

## Building

`make build` writes `bin/pao` with its version stamped in: `git describe` of the checkout, its commit and the build time. `pao version` prints them, as `pao-v0.1.0-36-g13f6717 (commit 13f67178a640, built 2026-11-29T13:52:34Z)`. A plain `go build ./cmd/pao` works too, and reports Go's own module version with the commit and that commit's time.
