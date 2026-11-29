# personal-agent-orchestrator (pao)

pao routes input to coding-agent harnesses across a per-machine node mesh. It is driven mostly from chat, and treats every capability — including a judge — as a routable agent.

The design is recorded as Architecture Decision Records in [`adr/`](adr/README.md): broad decisions first, detail in successive ADRs.

Status: early development. The single-node MVP is being built against the Accepted ADRs; see [AGENTS.md](AGENTS.md) for the layout and conventions.

To drive pao in plain words, see [the governor](docs/governor.md).

To run pao as a service so its agents outlive a restart, and to reach its management UI, see [running pao](docs/running.md).

To let an agent run a bounded set of commands on a host, see [running commands on a host](docs/commands.md).

What pao does and does not promise about keeping an agent within bounds is in [SECURITY.md](SECURITY.md).
