# ADR 0131: Each pao instance runs independently

**Status:** Implemented

**Supersedes:** 0013, 0017, 0018 and 0054 (which replaced 0001). Builds on 0059 and 0130. Refs #800.

## Context

ADR-0130 puts the operator, people, agents and channels on one installation. A master directory, a second network listener and remote command forwarding make the same operation depend on two installations and their views of ownership.

## Decision

1. Run one independent daemon per machine. Each operator connects to that daemon. Remove master election, failover, peer keys, heartbeats, remote directories and all inter-node RPCs from ADRs 0013 and 0017. Each installation owns its configuration and state.
2. Keep the local model from ADRs 0001 and 0054. A user works from chat and uses the management UI for setup, launch and binding. The router selects local coding agents by name or tag. It delivers input through the terminal and reads output from the harness transcript. Keep orchestrator settings separate from agent profiles and apply ADR-0059 to sender visibility. ADR-0130 governs approvals and capabilities. A person may bind only their own agent to their own channel.
3. Keep the local watch behavior from ADR-0018. An authorized operator can follow a local transcript on demand, independently of a paused channel stream. Enforce access checks and reader limits, and release the reader when the request ends. Remove remote watches.
4. Message, harvest, prompt and gate identifiers belong to one installation. Keep the channel and native message ID pair from ADR-0021, including opaque native IDs containing colons. Drop node qualifiers. A missing agent or message stays missing.

## Consequences

Remove the mesh settings before upgrading. Connect to the installation running the agent to start it, answer a question or read a harvest. There is no automatic forwarding or promotion. [Section 7 of the simplification plan](https://github.com/yaad-index/personal-agent-orchestrator/blob/6f567efe5116aeed48a553f3fd31369a565bbf17/docs/design/simplification-plan.md#7-several-machines-without-a-mesh) describes a future shared task source for coordination between installations. This change does not implement that source.
