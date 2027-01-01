# pao's documentation

These pages are how to set up, run and use a pao node, written from what the code on `main` does. Why pao is built as it is lives in the Architecture Decision Records ([adr/README.md](../adr/README.md)).

## Start here

- [Getting started](getting-started.md): install pao, configure a node, run it, and reach an agent from the command line and from a chat.
- [Concepts](concepts.md): the model in one page, with a link to the full page for each part.
- [Set up Codex with a ChatGPT subscription](codex.md) walks through a writable agent on an existing node.
- [Set up a Claude Code agent](claude-code.md) adds a Claude Code agent to a node you already run.
- [Compare Claude Code and Codex](multi-runtime.md#compare-workflows) and set up both on one node.

## Setting up a node

- [Agents and profiles](agents.md): the profiles every agent is started from, and moving from agent files.
- [Tags](tags.md): what a tag carries (tools, skills, folders, danger groups), who may put one on an agent, and the MCP servers tools come from.
- [Permissions and confinement](permissions.md): permission modes, danger levels and groups, an agent's own files, its ssh and folders, and what confinement hides.
- [Channels and people](channels.md): providers, channels and their owners, media and voice, and the file pao manages.
- [Accounts and credentials](credentials.md): every credential a node holds, and who ends up holding it.
- [Budget](budget.md): accounts, what pao knows of what is left, and overriding a fault.
- [Running commands on a host](commands.md): a tag that runs a bounded set of commands on another host.
- [Tasks](tasks.md): tasks, triggers, running unattended and secrets.

## Operating it

- [Node operator tools](node-operations.md) lists the operations available to a node manager.

- [Running pao as a service](running.md): systemd, what a restart keeps, and attaching to an agent's terminal.
- [Metrics](metrics.md): what pao counts and measures, served for Prometheus at `GET /metrics`, and alerts to start from.
- [Notices and the operational folder](notices.md): the level of each notice pao sends, the folder that keeps every one, its rotation, and choosing what chat shows.
- [Updating pao itself](self-update.md): the node moving itself to a newer release, checked before the swap and rolled back if it does not start.
- [The management UI](ui.md): each page and what it does.
- [The command line and chat commands](cli.md): every `pao` command and every `/pao` command.

What pao does and does not promise about keeping an agent within bounds is in [SECURITY.md](../SECURITY.md).

## For contributors

- [The pao 1.0 simplification plan](https://github.com/yaad-index/personal-agent-orchestrator/blob/72efc715adb3c68019a3f444d837f7f14debf061/docs/design/simplification-plan.md) and [the goals behind it](../adr/0130-pao-is-a-personal-orchestrator.md)
- [Adding a runtime](design/adding-a-runtime.md)
- [Runtime conformance and real CLI tests](design/runtime-tests.md)

## How these pages stay current

- **They describe what is built.** An ADR records a decision, and may be proposed, built in part or not built yet. Each ADR's status line says which. These pages describe only what `main` does. Where a page names an ADR, it is for the reasoning, not for the behaviour.
- **A change that changes what an operator sees changes these pages in the same pull request**: a setting, a command, a page of the UI, a refusal or a default. A setting's example in these pages is one that loads. One example, the reviewer's fence in [tags.md](tags.md), is loaded by a test, so the test fails when the page and the code part.
- **A gap is an issue.** Where something an operator would look for is not built or only in part, these pages say so, and the gap is an open issue. The table below lists them.

## Not built yet

| What | Page | Issue |
|---|---|---|
| List and revoke personal approvals | [tags](tags.md#control-after-launch) | [#1148](https://github.com/yaad-index/personal-agent-orchestrator/issues/1148) |
| Delegated Codex profiles beyond operator-owned read-only reviews | [backend comparison](multi-runtime.md#compare-workflows) | [#602](https://github.com/yaad-index/personal-agent-orchestrator/issues/602) |
| Native Codex memory across disposable workers | [backend comparison](multi-runtime.md#compare-workflows) | [#661](https://github.com/yaad-index/personal-agent-orchestrator/issues/661) |
| Each agent confined under a uid of its own | [permissions](permissions.md) | [#514](https://github.com/yaad-index/personal-agent-orchestrator/issues/514) |
| A person other than the operator steering pao from a channel they own | [channels](channels.md) | [#530](https://github.com/yaad-index/personal-agent-orchestrator/issues/530), [#524](https://github.com/yaad-index/personal-agent-orchestrator/issues/524) |
| Liveness for an agent, and a quiet-hours notifier | [running](running.md) | [#522](https://github.com/yaad-index/personal-agent-orchestrator/issues/522), [#526](https://github.com/yaad-index/personal-agent-orchestrator/issues/526) |
| An agent fetching or quoting a message by id, and platform reactions | [channels](channels.md) | [#523](https://github.com/yaad-index/personal-agent-orchestrator/issues/523) |
| A task's capability from its tags alone, and an external task manager | [tasks](tasks.md) | [#520](https://github.com/yaad-index/personal-agent-orchestrator/issues/520) |
| Tasks owned by a person rather than an agent | [tasks](tasks.md) | [#476](https://github.com/yaad-index/personal-agent-orchestrator/issues/476) |
| Operational metrics | [running](running.md) | [#474](https://github.com/yaad-index/personal-agent-orchestrator/issues/474) |
| `/pao mode`'s own help, which still describes auto and skip as they were before danger levels | [cli](cli.md) | [#553](https://github.com/yaad-index/personal-agent-orchestrator/issues/553) |
