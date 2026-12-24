# Concepts

This is pao's model in one page, as it is built. Each section points to the page that covers it in full. Why each part is as it is lives in the ADRs ([adr/README.md](../adr/README.md)).

## A node, its operator and its people

A *node* is one independent pao process with its own agents, configuration and state. Connect to the instance running the agent you want to use. Agent names, tags, message IDs and gate questions are local to that instance. [Section 7 of the plan](https://github.com/yaad-index/personal-agent-orchestrator/blob/6f567efe5116aeed48a553f3fd31369a565bbf17/docs/design/simplification-plan.md#7-several-machines-without-a-mesh) describes future coordination through shared tasks.


The *operator* is whoever holds the node's token: the command line, the API and the management UI act as the operator. The operator acts for the node's *owner*, the person named `owner` in `pao.yaml`.

A *person* is someone pao knows: a name, the chat accounts bound to them, the tags they hold, and whether they act as the operator. People are added with `pao identity add` or on the People page, and their chat accounts bound by an invitation they answer with `/register`. Every agent belongs to one person, its *user*.

## Agents

An *agent* is a backend, such as Claude Code, running in a tmux session that pao drives: pao types what is sent to it, follows its transcript for what it says, and stands between it and every tool it calls. There are three kinds ([agents.md](agents.md)):

- A **configured agent** is a file in the agents directory. The operator starts, stops and restarts it, and it keeps its conversation until it is restarted.
- A **temporary agent** is spawned from a recipe, by the operator, by a chat command or by another agent. It lives until its kill, which keeps what is in its working directory as a *harvest*. A later launch can continue from a harvest.
- A **one-off** is a temporary agent pao spawns to work one task, and kills when the task is over.

How an agent runs is its *template*: the backend, its start-up command, its ready pattern and its transcript format. A configured agent names its template. A *recipe* is a template that also says where a spawned agent's working directory comes from (a git clone, or files it is given) and what every agent spawned from it carries.

Agents outlive a pao restart: pao takes each one back when it starts again ([running.md](running.md)). A restart of the tmux server or the host ends them.

## Channels

pao is reached from chat ([channels.md](channels.md)):

- A **provider** is one connection to a chat platform: one bot, with its credential. This build has two kinds, `bot` and `gateway`.
- A **channel** is one conversation on a provider, a private chat or a group or a topic, and the one person it belongs to. pao acts only on a message in that conversation from that person, and records everything else as rejected.
- A channel's **default agent** answers it, and the channel shows that agent's words and pao's own.
- The **local channel** is the node's own: `pao chat`, `pao message` and the UI talk to agents through it.
- An agent's output can also be **bound** to more places, such as a group or a log channel (`pao bindings`, the Output routing page).

pao reaches each person on one channel of theirs, where it puts its questions about their agents and its notices.

## Tags and access

A **tag** is how anything is given to an agent ([tags.md](tags.md)). A tag's bundle, in `pao.yaml`, can carry:

- **tools**: an MCP server's tools, by their pao-side names `<server>__<tool>`, or pao's `exec` tool;
- **skills**: instruction files its agents read when the work calls for them;
- **folders** a sandboxed agent sees, and a **memory folder** that outlives each agent ([permissions.md](permissions.md#a-tags-folders));
- **hosts**: those an `exec` block reaches ([commands.md](commands.md)) and those the agent's own ssh reaches;
- **danger groups**, which raise the level of what it gives;
- a **mode**, which an agent carrying the tag can't be looser than.

An agent *carries* tags: a configured agent the ones in its file, a temporary agent its recipe's and its spawn's, a one-off its recipe's and its task's. A tag named after a person is that person's *owner tag* and marks the agent as theirs. `pao agent tags` changes what a running agent carries, from its next call.

A **grant** lets a subject, the operator, a person who is not the operator (`person:<name>`) or an agent, reach agents (by name or by a tag they carry) or tools (by a tag, or one of pao's own tools by its name). `pao access grant` and the People page's Access tab set them. An agent may give another agent only tags it holds: it carries the tag and has a grant reaching agents that carry it.

## The gate

Every tool call an agent makes goes through pao's gate before it runs ([permissions.md](permissions.md)).

- Every action has a **danger level**: green, yellow or red. What is yellow or red is set in named **danger groups**: pao ships some, the node changes them under `gate.groups`, and a tag adds its own.
- An agent runs in a **permission mode**: `ask` (the default) asks about whatever no rule or earlier answer allows, `auto` runs green, `skip` runs green and yellow, `plan` runs only reads. A red action is asked in every mode.
- A **deny** or **ask** rule in the node's policy file comes before everything.
- An agent's own working directory and inbox are its own: its file tools run there unasked.
- A question goes to the operator, on their channel and on the Approvals page. "Always" remembers an allow, which the Approvals page can take back. An unanswered question is denied after `gate.ask_timeout`.

**The sandbox** is the fence behind the gate. A sandboxed agent sees only its own working directory and what it needs to run, and reaches the network only through its own proxy. Every agent runs sandboxed, whatever its mode, unless its own file sets `unconfined: true` ([permissions.md](permissions.md#running-an-agent-outside-the-sandbox)). A node that cannot sandbox starts only agents set so.

## Tasks and triggers

A **task** is a unit of work pao gives to an agent: a description, what done means, and the tags it needs ([tasks.md](tasks.md)). pao gives an open task to a free agent that carries its tags, or else spawns a one-off from a recipe that carries them, and the agent reports on it with `report_task`. Tasks are made with `pao tasks create`, on the Tasks page, or by an agent with `create_task`.

A **trigger** makes a task when it fires: on a schedule, by hand, or by a call from another system. A task can run unattended, under its own standing authorization, only where the operator owns it and listed its tags in `unattended_tags`.

A **secret** is a credential the node holds, given to the agents that carry one of its tags: put into their calls to named hosts, never seen, or as a file.

## Accounts and budget

An **account** is what an agent's backend draws on, such as a subscription. pao knows how much of each is left and holds work back from an account at its floor ([budget.md](budget.md)). Credentials of every kind are summed up in [credentials.md](credentials.md).
