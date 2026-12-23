# pao's documentation

These pages are how to set up, run and use a pao node, written from what the code on `main` does. Why pao is built as it is lives in the Architecture Decision Records ([adr/README.md](../adr/README.md)).

## Start here

- [Getting started](getting-started.md): install pao, configure a node, run it, and reach an agent from the command line and from a chat.
- [Concepts](concepts.md): the model in one page, with a link to the full page for each part.
- [Set up Codex with a ChatGPT subscription](codex.md) walks through a writable agent on an existing node.
- [Set up a Claude Code agent](claude-code.md) adds a configured Claude Code agent to a node you already run.
- [Compare Claude Code and Codex](multi-runtime.md#compare-workflows) and set up both on one node.

## Setting up a node

- [Agents, templates and recipes](agents.md): configured agents, the templates they run on, and the recipes temporary agents are spawned from.
- [Tags](tags.md): what a tag carries (tools, skills, folders, danger groups), who may put one on an agent, and the MCP servers tools come from.
- [Permissions and confinement](permissions.md): permission modes, danger levels and groups, an agent's own files, its ssh and folders, and what confinement hides.
- [Channels and people](channels.md): providers, channels and their owners, media and voice, and the file pao manages.
- [Accounts and credentials](credentials.md): every credential a node holds, and who ends up holding it.
- [Budget](budget.md): accounts, what pao knows of what is left, and overriding a fault.
- [Running commands on a host](commands.md): a tag that runs a bounded set of commands on another host.
- [Tasks](tasks.md): tasks, triggers, running unattended and secrets.

## Operating it

- [Running pao as a service](running.md): systemd, what a restart keeps, and attaching to an agent's terminal.
- [The management UI](ui.md): each page and what it does.
- [The command line and chat commands](cli.md): every `pao` command and every `/pao` command.
- [The governor](governor.md): driving pao in plain words.

What pao does and does not promise about keeping an agent within bounds is in [SECURITY.md](../SECURITY.md).

## For contributors

- [Adding a runtime](design/adding-a-runtime.md)
- [Runtime conformance and real CLI tests](design/runtime-tests.md)

## How these pages stay current

- **They describe what is built.** An ADR records a decision, and may be proposed, built in part or not built yet. Each ADR's status line says which. These pages describe only what `main` does. Where a page names an ADR, it is for the reasoning, not for the behaviour.
- **A change that changes what an operator sees changes these pages in the same pull request**: a setting, a command, a page of the UI, a refusal or a default. A setting's example in these pages is one that loads. One example, the reviewer's fence in [tags.md](tags.md), is loaded by a test, so the test fails when the page and the code part.
- **A gap is an issue.** Where something an operator would look for is not built or only in part, these pages say so, and the gap is an open issue. The table below lists them.

## Not built yet

| What | Page | Issue |
|---|---|---|
| One native ChatGPT sign-in across concurrent Codex agents | [backend comparison](multi-runtime.md#compare-workflows) | [#596](https://github.com/yaad-index/personal-agent-orchestrator/issues/596) |
| Temporary Codex recipes and scheduled one-offs | [backend comparison](multi-runtime.md#compare-workflows) | [#602](https://github.com/yaad-index/personal-agent-orchestrator/issues/602) |
| Native Codex memory across disposable workers | [backend comparison](multi-runtime.md#compare-workflows) | [#661](https://github.com/yaad-index/personal-agent-orchestrator/issues/661) |
| A judge that answers gate questions before the operator; ask mode goes straight to the operator | [permissions](permissions.md) | [#521](https://github.com/yaad-index/personal-agent-orchestrator/issues/521) |
| Reloading the configuration without restarting pao | [tags](tags.md) | [#507](https://github.com/yaad-index/personal-agent-orchestrator/issues/507) |
| An agent taken back after a restart reaching pao's tools again without its own restart | [running](running.md) | [#554](https://github.com/yaad-index/personal-agent-orchestrator/issues/554) |
| The Agents page and launch form showing an agent's built-in tools and what turned the rest off | [agents](agents.md) | [#370](https://github.com/yaad-index/personal-agent-orchestrator/issues/370) |
| An agent sending a file to its user on its own | [channels](channels.md) | [#475](https://github.com/yaad-index/personal-agent-orchestrator/issues/475) |
| Memory kept by pao itself (namespaces, memory tools), and memory carried by a template | [tags](tags.md) | [#519](https://github.com/yaad-index/personal-agent-orchestrator/issues/519), [#528](https://github.com/yaad-index/personal-agent-orchestrator/issues/528), [#529](https://github.com/yaad-index/personal-agent-orchestrator/issues/529) |
| Each agent confined under a uid of its own | [permissions](permissions.md) | [#514](https://github.com/yaad-index/personal-agent-orchestrator/issues/514) |
| A person other than the operator steering pao from a channel they own | [channels](channels.md) | [#530](https://github.com/yaad-index/personal-agent-orchestrator/issues/530), [#524](https://github.com/yaad-index/personal-agent-orchestrator/issues/524) |
| Liveness for a configured agent, and a quiet-hours notifier | [running](running.md) | [#522](https://github.com/yaad-index/personal-agent-orchestrator/issues/522), [#526](https://github.com/yaad-index/personal-agent-orchestrator/issues/526) |
| Mesh failover and promotion, and configuration pushed across the mesh | [concepts](concepts.md) | [#525](https://github.com/yaad-index/personal-agent-orchestrator/issues/525), [#527](https://github.com/yaad-index/personal-agent-orchestrator/issues/527) |
| An agent fetching or quoting a message by id, and platform reactions | [channels](channels.md) | [#523](https://github.com/yaad-index/personal-agent-orchestrator/issues/523) |
| The governor's removal (ADR-0048) | [governor](governor.md) | [#532](https://github.com/yaad-index/personal-agent-orchestrator/issues/532) |
| Data sources that a task works on and writes back to | [tasks](tasks.md) | [#518](https://github.com/yaad-index/personal-agent-orchestrator/issues/518), [#531](https://github.com/yaad-index/personal-agent-orchestrator/issues/531) |
| A task's capability from its tags alone, and an external task manager | [tasks](tasks.md) | [#520](https://github.com/yaad-index/personal-agent-orchestrator/issues/520) |
| Tasks owned by a person rather than an agent | [tasks](tasks.md) | [#476](https://github.com/yaad-index/personal-agent-orchestrator/issues/476) |
| A per-user orchestrator and vault | [concepts](concepts.md) | [#517](https://github.com/yaad-index/personal-agent-orchestrator/issues/517) |
| Operational metrics | [running](running.md) | [#474](https://github.com/yaad-index/personal-agent-orchestrator/issues/474) |
| `/pao mode`'s own help, which still describes auto and skip as they were before danger levels | [cli](cli.md) | [#553](https://github.com/yaad-index/personal-agent-orchestrator/issues/553) |
