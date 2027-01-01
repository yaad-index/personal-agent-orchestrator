# Channels and people

pao is reached from chat through channels. A provider is the connection to a chat platform, a channel is one conversation on it that belongs to one person, and that conversation's default agent answers it. This page is how channels, the people who own them and what they send are set up. Adding a person and their chat account is under the People page in [ui.md](ui.md) and `pao identity` in [cli.md](cli.md).

## A channel is one conversation of one owner

A chat channel is one conversation and the one person it belongs to. pao acts on a message only when it comes from that conversation and from that person. Anything else, whoever sends it and wherever it is sent, reaches no agent and is answered with nothing. That covers a group the bot was added to, another topic of the same group, the owner writing somewhere else, and anyone else writing in the channel's own conversation. The one thing pao answers outside a channel is `/claim` with a token, by which an owner makes a conversation a channel defined in the UI (see the Conversations page in [ui.md](ui.md)); it reaches no agent either. Each such message is kept in the record of rejected messages, with its sender and its text, for you to read (`pao inbound rejected`, or the UI's rejected page). Everything the channel shows goes to that one conversation. pao's own questions and notices are the exception: they also go to the owner's private conversation with the bot, where nobody else reads them, and a button pressed there is the owner's answer.

```yaml
providers:                # platform connections, defined here only
  - name: bot1
    kind: bot
    credential_env: PAO_BOT_TOKEN
    options:
      endpoint: "https://<bot API host>/bot{token}/{method}"
  - name: bot2
    kind: bot
    credential_env: PAO_TEAM_BOT_TOKEN
    options:
      endpoint: "https://<bot API host>/bot{token}/{method}"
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

A provider of kind `bot` is a bot that polls an HTTP bot API for its messages and sends through the same API. It takes three options:

```yaml
options:
  endpoint: "https://<bot API host>/bot{token}/{method}"   # required: the API's URL, as a template
  poll_timeout: 30        # optional: how long one poll waits, in seconds; 0 to 60, 30 by default
  message_limit: 4000     # optional: the longest message sent; 100 to 4096, 4000 by default
```

`endpoint` must end in `/bot{token}/{method}`, and must not hold either placeholder anywhere else. pao puts the provider's credential and the API method in their places, so the credential is never written in the file. A Bot API server of your own goes here too. Any other option is refused when the configuration loads.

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

In **Conversations**, choose an agent under **answered by** to route incoming messages to it and mirror its output here. For an existing default that only answers, choose **Mirror output here**. Moving or clearing the assignment moves or clears its mirror too. A separate binding in **Output routing** keeps its own level and prefix and takes precedence for the same conversation.

Both directions take effect together and survive agent and node restarts. On nodes using the managed file, pao saves them under `routes.assignments` in `managed.yaml` (or the configured managed path). The stream control and **Output routing** write `routes.streams` and `routes.bindings`. Each section starts from its previous state file until its first managed change. An empty section stays empty after restart. With `managed: none` the state files remain in use.

A channel is also one agent's: its default agent. Everything the owner writes there goes to that agent, and the channel shows that agent's words and pao's own, and no other agent's. Every line pao sends a person, in any channel, starts with pao's mark: a notice, a question, an error, the answer to a command or to a button, and a file's caption, so it is never taken for the agent's words. A notice is marked **`(pao)(level)`**, bold, with its level, `info`, `warn` or `error`: `(pao)(warn): …`. Everything else pao says is marked `(pao): ` with no level and nothing bold. Each channel shows the bold its own way: Telegram as bold text, Discord as `**(pao)(warn)**`; a channel without formatting shows the mark plain. The mark uses parentheses, which no channel needs escaped, so Discord shows it with no backslashes. The mark is fixed. See [Notices](notices.md#how-a-notice-looks-in-chat). Addressing another agent from the channel, by name or by a tag, is answered `only <agent> is reached from this channel.` and goes nowhere. A channel with no default agent reaches none.

Every agent belongs to a user, found from whoever started it (ADR-0078). Only a channel its user owns may be its. The operator acts for the node's owner, named in `pao.yaml`:

```yaml
# pao.yaml
owner: alice    # the person the operator's agents belong to
```

At its first start, if no person of that name exists, pao adds the owner as a person and makes them an operator, and logs it. A person who already exists is left as they are. Until the owner has a channel of their own, pao asks and tells them on the local channel, which the UI shows.

So an agent the operator spawns, from the command line, the UI, a chat command or a task the operator owns, is the owner's. `pao spawn --user <person>`, or the UI's "Belongs to", gives it to another person on the node instead; a name that is no person is refused. An agent passes its user to any agent it launches. For an internal launch request from a person, the manager assigns that person as the user. With no owner set and no user named, the operator's spawn is refused. The operator or agent that launched an agent reaches it while it exists, with no grant: it can message it, watch it and kill it, an agent's kill still asking the gate. The Access page lists it under its launcher.

An agent the operator launches onto a chat channel is that channel's agent too, from the one launch: it answers what is written there, as well as talking there (ADR-0079). The local channel has no default agent, so a launch onto it binds output only. A launch onto a channel that isn't its user's is refused before anything is made. A channel that already has an agent refuses the launch unless it says take over: `pao spawn --take-over`, `/pao spawn <profile> [name] --take-over`, or Take over in the UI's form, which shows which agent answers there now. A launch that takes over answers on the channel until it ends, by its kill, or by its session ending while pao is down, and the agent it took the channel from then gets it back, unless the channel's default was changed in the meantime. An agent's launch and a task's one-off stay output only. The operator can [choose a one-off's channel](tasks.md#choosing-a-tasks-output-channel) at task creation and redirect it while it runs.

A person's name is a tag too: on an agent it marks the agent as theirs (ADR-0065). So a person can't be added under a name that an agent already carries as a tag, unless that agent's `user` is that person. Rename the tag or pick another name for the person first.

Setting a channel's default agent is refused unless the agent's `user` is the channel's `owner`, and unless you own the channel: the UI and the API set it as the node's `owner` (below). An agent is the default of one channel at a time: making it another's moves it there. pao warns at start about a channel whose owner is no subject it knows, since that channel acts on nothing until the subject is added.

### A channel's owner steers it

A channel's owner steers it, whether or not they are an operator (ADR-0128). What they write there reaches the agents they reach. An operator reaches what the operator is granted. Other people reach only their own agents carrying at least one tag they hold. Use `pao identity tags <user> --add <tag>` after reviewing the [whole bundle](tags.md).

An owner may run a channel's steering commands: `/pao stream`, `bind`, `unbind`, `bindings` and `view`. Each is refused on a channel they don't own, as if it did not exist, and so is any agent they don't reach. Use `/pao tags` and `/pao profiles` to see your tags and the profiles you may launch from, and `/pao spawn <profile> --tag <tag>` on your channel to launch for yourself. You can [control your own agents](tags.md#control-after-launch) while you hold one of their tags, and answer their gate questions on your permission channel. The operator handles node administration ([cli.md](cli.md), "Chat commands").

Binding an agent's output to a channel, by `/pao stream`, `/pao bind`, the UI or the API, and setting a channel's default agent are the owner's alone, the operator's included:

- the agent must be the channel owner's own, by its `user`;
- the operator binds or sets a default only on a channel they own, and only their own agents. On another person's channel, even to that person's agents, the answer is as for a channel that does not exist;
- the UI, the API and the local channel act as the node's `owner`. With no `owner` set, they bind nothing and set no default;
- a binding names an agent of its destination's owner. A `group:` is its channel's owner's, a `private:<person>` that person's and `channel:local` the node's `owner`'s. A binding kept from before that breaks this is dropped at start, and the log says why.

Configuration names no agent (ADR-0146): a `bindings:` list in `pao.yaml`, and `bindings`, `streams` or `defaults` in a person's `routes.yaml`, stop the configuration loading, naming the entry. Set them on the running agent instead, from chat (`/pao bind`, `/pao stream`), the CLI (`pao bindings add`, `pao stream`, `pao channel default`) or the UI. pao keeps what is set this way across restarts, and drops one whose agent is gone when it next starts.

The operator keeps `/pao view` on every channel.

A non-operator owner's channel is their private conversation with the bot: a group's members are still operators only.

### Claiming a channel

A conversation becomes a channel only by a claim (ADR-0083, ADR-0128 point 4). At the Conversations page, the operator gives a one-time token, which lasts ten minutes and works once:

- **For a named owner.** Only that person can post it, in that conversation, on that provider.
- **Left open, for a group or a topic.** The first person pao knows who posts it there owns the channel. pao knows a person once they have registered with an invitation (`/register`). A sender bound to no one, or to an agent, cannot claim. An open token is given only for a conversation that is no channel yet, under a name no channel has. A private conversation is always one person's, so its owner is named.

A claim never takes a channel that exists. To give a channel another owner, the operator names the new owner on the Conversations page. That gives a token only the new owner completes, by posting it in the channel's conversation; the current owner can't. Until they do, nothing changes. When they do, every binding, stream and default agent on the channel that names an agent of the former owner is cleared. If pao cannot clear them all then, it tries again each time it starts, and only ever clears the former owner's, so what the new owner sets meanwhile is kept.

A person can get a token in chat too, with managed configuration on: `/pao channel add <name> <provider> <target>` gives one, privately, for a channel of their own, on a running provider they registered on. They post it in that conversation as any claim. The same command moves a channel of theirs to another conversation or provider, and `/pao channel remove <name>` removes one. `/pao channels` lists theirs. A person's channel is one they added and still own (ADR-0160): a channel the admin gave them is theirs to steer, but it is not listed there and they may not change or remove it. The admin may do all of this for any channel, and may name another owner or leave a group's claim open.

What a person may not do:

- Changing or removing another person's channel is answered as if it did not exist.
- Adding one under a name another channel has is refused as a name that is taken. So is a name the node has served a channel under before, even after that channel was removed: the name keeps its channel's id and history, so choose a new one. A removal leaves bindings and saved streams that name the channel as they are.
- A person's token waiting to be posted holds its channel name and its group or topic: another person's request for either is refused until it is posted or expires. The admin's token is the exception: it replaces any waiting token, a person's included.
- If the channel becomes someone else's before a person's token is posted, posting it changes nothing. The admin's token is not checked that way: it defines the channel as the admin asked.

For a group or a topic target, the channel lists that group. A channel that moves within its group keeps the group's name and settings; otherwise the group is named after the channel.

The replies to these commands, errors included, go to the one who asked, privately, also when asked in a group. An error names no file on the node. When the configuration cannot be read or written, or would not load with the change, the reply says only that, and why is in the node's log for the admin.

A refused claim is answered only with "that claim was not accepted.", and every claim is in the record of rejected messages.

An agent reads each message as its text alone. With one owner to a channel, who sent it is not in doubt. Where it would be, as when agents talk to each other, `message_prefix` puts the sender before it: `name` as `[alice]: text`, or `channel` as `[alice@chat]: text`, naming the channel the message came in on. `off` is the default. Set it for the node in `pao.yaml`, or for one agent in its profile, which wins. A message that came in on no channel, such as one from an agent over MCP, shows the sender alone under `channel`. Before this setting, every agent read `[sender]: text`; set `message_prefix: name` in `pao.yaml` to keep that.

Each person has a **base channel**. Notifications and permission asks both follow it by default. Each message goes to the person once, even when they use several services.

Under **Access → People → Edit**, choose a channel for each setting and save it. Changes apply to the next delivery.
- **Base channel** is the default for both settings. You can also set it with `pao identity add <user> --permission <channel>` or `pao identity permission <user> [<channel>]`. Without a selection, pao writes privately on the first of the person's channels in configuration order, preferring a private channel.
- **Notifications and task results** covers notices about agents, reminders, task results and node messages. It shows only the notices at or above the person's **chat level**, warn by default, so warn and error, with info kept only in the folder. Every notice, at every level, is also kept in the person's operational folder, `<state_dir>/operational/<user>/notices.jsonl`. See [Notices and the operational folder](notices.md).
- **Permission asks** covers gate questions and interactive prompts. Personal approvals go to the agent owner. The operator handles interactive menus and node administration.

Choose the same channel for both or pick different ones. **Use base channel** follows future changes to the base. An explicit selection stays fixed. Each choice must belong to the person and may be a group or topic. If an override becomes unavailable, pao falls back to the base. If the base becomes unavailable, pao uses the private default.

- **What an agent says unprompted:** an agent's words with no conversation to answer, such as after a message from another agent, go to each person once (ADR-0087). That is their base channel, where it shows that agent's words, and otherwise the first of their channels that does, a private one before a group's. A channel shows only its own agent's words, so a person whose channels are all another agent's doesn't see them in chat. The local channel shows them too. A reply to a message still goes where the message came from, and an agent's bindings still add their own places.
- **What an agent says working on a task:** pao's message about a task, its brief, a comment, a cancel, a trigger firing it, starts the agent's turn for the task's owner (ADR-0088). What the agent says then goes to the people the task is for, each once, in the same way: the user of the agent that owns it, or, for a task the operator owns, the operators. It never goes to the conversation that last spoke to the agent, a group included. The next message to the agent from a channel starts its turn there again.

Some things are not affected:
- an agent's stderr binding, where it has one, still decides where pao's messages about that agent go;
- an answer to a command goes where the command was sent;
- an agent's bindings still show its output where they name;
- the local channel still shows the node's messages, the notices among them at or above the node owner's chat level.

### Sign-in codes for the user UI

A person signs in to the user UI at `/me` with a one-time code pao sends to their private chat (ADR-0162). The sign-in page is not built yet; the code is asked for with `POST /me/api/code` ([The user UI](ui.md#the-user-ui-at-me)). It goes to their **base channel** only when that is a private conversation with exactly one account of theirs on its service, and never to a group or topic, with no fallback. It is not stored, not logged and not shown to anyone else, and it is not a notice, so the chat level does not hold it back. pao sends a code only through a channel that delivers each message to the conversation it is for alone, as the chat services' channels do. The local channel shows every message to everyone following it, so pao never sends a code there: a person reached only on the local channel, such as a node owner with no chat, cannot sign in at `/me` and uses the admin UI instead.

The message reads `Your pao sign-in code is 1234-5678. It works once, for 10 minutes.` A person who did not ask for it can ignore it: only someone who reads that chat can use it. Whether a code was sent or not, the sign-in page answers the same, so a name typed there does not show whether it is a person's.

### Photos, files and voice

A photo, a file, a video or an animation an admitted person sends goes to the channel's agent, or to the agent whose message it answers. pao fetches it through the channel's own connection, so the service's credential never reaches the agent, and keeps it in `<state_dir>/inbox/<agent>/`, readable by pao's user alone, never in the agent's working directory. The agent reads where it is, and the caption on the next line:

```
[photo: /var/lib/pao/state/inbox/notes/20261129T180000Z-1a2b3c4d-photo.jpg]
what is this?
```

A file is named with its type and size: `[file report.pdf (application/pdf, 1.2 MB): <path>]`. The agent opens it by that path, which works because pao's gate allows its reads, and keeps it by copying it into its working directory with `copy_file` (see [permissions.md](permissions.md#an-agents-own-working-directory)). A caption is only ever the message's text: never a command, an address or a registration.

A voice note or an audio file is transcribed, where the node has somewhere to send it. Name an OpenAI-compatible transcription endpoint, one with `/audio/transcriptions` under the URL given:

```yaml
speech:
  url: http://stt.lan:8123/v1     # pao posts the recording to <url>/audio/transcriptions
  language: en                    # optional: the language spoken; left out, the endpoint tells
  secret: stt-token               # optional: a secret sent as the endpoint's bearer token
  echo: false                     # optional: post voice note transcripts in the same chat
  max_seconds: 600                # optional: the longest recording sent; 600 by default
```

The agent then reads what was said, and where the recording is kept:

```
[voice note, transcribed]: turn the hall lights off
(recording: /var/lib/pao/state/inbox/notes/20261129T180000Z-1a2b3c4d-voice.ogg)
```

Any channel owner can send a voice note under the same rules as text. Set `speech.echo: true` on the node to have pao reply in the same chat after delivery, for example `(pao): Heard: turn the hall lights off`. Everyone in a group can see this reply. It includes neither the caption nor the recording path. For silence it reads `(pao): Heard: (nothing could be made out)`. Echo is off by default and does not apply to ordinary audio files.

Without `speech`, a voice note or an audio file is refused, and the recording goes nowhere. A recording the endpoint can't transcribe is refused with why, and nothing is kept. Choose the endpoint knowing a person's voice goes there: one on your own network keeps it there.

The operator can also use **Send a file** on the [Agents page](ui.md). Files arrive in the same private inbox with the same file notice and caption. The UI streams chunks to disk under its own limit, `ui_upload_max_mb` (4096 MiB by default).

Kept media lasts `inbox_days`, 30 by default, and is removed at start and daily after that. An agent's empty inbox is removed with it only once the agent is gone. The management UI never serves it.

Media is taken for any agent of this node, and only from someone the channel admits (ADR-0080). A sandboxed agent sees its own inbox and no other agent's. Anything else is refused with a reason and recorded on the Rejected page, never dropped unseen: voice without `speech`, a recording longer than `max_seconds`, a sticker or a location, media for an unknown agent, or one too large.

The largest file taken from a channel is `inbox_max_mb`, 20 by default, at most 2000:

```yaml
inbox_max_mb: 100   # optional: the largest file taken, in megabytes; 20 by default
```

A channel file is read whole into memory before it is kept, so set it with the node's memory in mind. A channel whose service hands a bot less has the lower limit: Telegram's public Bot API hands a bot files of up to 20 MB, whatever `inbox_max_mb` says. Behind a Bot API server of your own (the provider's `endpoint`), the limit is that server's: one run in its local mode hands over more, and a file it refuses is refused with the reason it gives. Discord hands over whatever its sender could upload, so there `inbox_max_mb` is the limit.

A file refused for its size is told to its sender where they sent it, with its size and the limit, and whose limit it is:

```
pao could not take the file, so it was not passed on: it is 25.3 MB, more than the 20 MB the channel hands a bot
```

If transcription fails, pao tells the sender even with echo off and delivers nothing, including any caption. For other refusals, text sent with media still reaches the agent, after a note of what it was not given, and the sender is told it was passed on:

```
[a file was sent with this and not passed on: it is 25.3 MB, more than the 20 MB the channel hands a bot]
what does rule 4 say?
```

### Files an agent sends its user

An agent sends its user files with `send_file`: a chart it drew, a report, a voice note. It names only the files and, optionally, words to go with them. The recipient is always the agent's user, and the agent never chooses where they go. They go to one place, the first of these that applies:

1. The conversation the agent's current turn came from, when it's on a channel the user owns.
2. The channel the agent is bound to as a whole.
3. The first standing binding of the agent's output to a channel the user owns.
4. The user's own channel, the one pao reaches them on. The file goes privately there, unless the user set a group channel as theirs.

A place on someone else's channel, a group where a reader may not see the agent's output, or a channel that can't carry a file is passed over. The local channel carries text alone. If no place is left, the send is refused and the agent is told why. Nothing is queued or retried.

pao reads each file's type from its content; a name only narrows what the content leaves general, such as `.md` for plain text. An image, a voice note (Ogg) or a video (MP4) is sent as the platform's own kind where it has one, and anything else as a document. The words go as the first file's caption, rendered as the agent's output is on that channel, or as a message before the files when they're too long for a caption. Each file is a message of its own.

Only a file the agent owns is sent: one in its working directory or its inbox, never in `.git` or its backend's own directory. The send is recorded in the agent's scope, with each file's name, type and size. pao keeps no copy of the file.

### Files pao sends

`outbound_files` sets what an agent may send and how large, per kind and per platform:

```yaml
outbound_files:
  max_per_call: 5      # optional: how many files one send takes; 5 by default
  types:               # optional: the types an agent may send; these are the defaults
    - image/*
    - audio/*
    - video/*
    - text/plain
    - text/markdown
    - text/csv
    - application/pdf
  max_mb:              # optional: the largest file of each kind, in megabytes
    photo: 10          # the defaults
    voice: 20
    video: 20
    document: 20
  providers:           # optional: one provider's own sizes, kind by kind
    tg:
      document: 15
```

A type is written as `application/pdf`, or as a family such as `image/*`. Setting `types` replaces the defaults. Each size is 1 to 2000. A provider's own size replaces the node's for that kind on its channels. Neither ever passes what the channel itself carries. Telegram's Bot API takes a photo of up to 10 MB, and pao sends any other file there up to 20 MB. Discord takes up to 10 MB from a bot. An image larger than a photo's size but within a document's goes as a document.

A file asked for with `/pao file` is held to the `document` size but not to `types`: the operator may still fetch any file of an agent's.

A file larger than its limit is refused before anything is uploaded. The answer gives the file's size, the limit, and whose limit it is:

```
report.pdf: it is 25.3 MB, more than the 20 MB this node sends
```

## The file pao manages

> On a node that has adopted the [configuration folder](getting-started.md#the-configuration-folder) (a `people/` directory beside `pao.yaml`), channels live in `people/<name>/channels.yaml`, one file per owner, and `managed.yaml` below is ignored and left as written. A channel with no person stays in `pao.yaml`.

pao never writes `pao.yaml`. Settings the management UI sets go in a second file, `managed.yaml` beside `pao.yaml` unless you name another:

```yaml
managed: managed.yaml   # the default; relative to pao.yaml's directory, or an absolute path
```

With `managed: none`, pao writes no configuration and the UI changes none of those settings. The file is created on pao's first write; until then it holds nothing. It takes channels, written as in `pao.yaml`, and nothing else: any other setting in it is an error.

At start, the channels of both files are joined. A channel, group or topic defined in both, by name or by number, stops pao from loading, and the error names both files; pao never picks one. pao writes the file only with content that loads and that this build's channel adapters accept, and writes it whole, so it is never half-written. Read it, back it up or delete it as you like, but don't edit it while pao runs: pao's next write replaces it. `pao config check` names it.

## References and reactions

An agent can call `fetch_message` with a unique `quote` such as
`{"quote":"which branch should ship?"}`, then use the returned `id`
for another fetch. Only recent messages in its scope since launch are
available. Missing or ambiguous quotes fail. The result includes text,
sender and reactions. It omits channel details and attachment paths.

On `send_message`, add `quote` to reply to a message shared with every
recipient. They see the excerpt above the answer. Ordinary replies
through the agent's stream need no reference.

Use `react_message` with `id` and `emoji` (for example 👍) to react as
the provider bot on an original inbound message. This uses the route gate
and needs the live native mapping. A restart or eviction can expire it.
The platform decides which emoji it accepts and may replace a previous
bot reaction. The local record identifies the agent that reacted.

The bot and gateway accept named users' standard emoji additions and
removals through the usual conversation and sender checks. Reactions
update the referenced message without starting a turn or answering a
permission ask. The bot needs administrator access to receive reaction
updates. Those updates lack a topic id, so topic-only channels cannot
be resolved from them. Anonymous counts and custom emoji are ignored.
