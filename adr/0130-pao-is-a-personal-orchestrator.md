# ADR 0130: pao is a personal orchestrator

**Status:** Partly implemented (the external task system that several installations share is not built)

**Supersedes:** ADR-0039 through ADR-0043, ADR-0004 and ADR-0075. The decisions carried forward from 0004 and the proposal retained from 0075 are recorded below.

## Context

One person wants to give a coding agent a job, let it work and see the result. A second person may use the same installation. A larger machine may be better suited to a particular job. Neither case requires a permanent orchestrator per person or a control plane spanning machines.

The [1.0 milestone](https://github.com/yaad-index/personal-agent-orchestrator/milestone/7) tracks the work. This record sets the direction. The [operator guides](../docs/README.md) describe what runs today.

## Decision

1. **Personal.** One operator administers the installation. Everyone else is a user. A single operator on a single machine can run pao without a separate task service.
2. **Safe from outside.** Keep management local and require no inbound network service for coordination. Treat agent input as untrusted. Authenticate the agent at the gate and give it a sandbox with its own home, a minimal environment and only its assigned resources. If the node cannot confine an agent, refuse the launch unless the operator explicitly allows an unconfined configured agent. Show that exception to the operator.
3. **Hands-off work.** Routine work can run without approval at every step. The sandbox bounds what the agent can reach. Its mode determines when to ask. A change of mode alone never grants a mount or a credential.
4. **People own their work.** A known person has external handles and a base channel for questions and notices. Each agent and channel has one owner. A user sees their own agents, channels and tasks. The operator can see all of them. An agent sends only to its owner's channels. Only the person who owns both the agent and the channel can bind them or set that default, even when the caller is the operator. Configuration without a caller must still match both owners.
5. **Tags grant capabilities.** Compute the effective set once from the agent's tag bundles. Use that same set for launch, dispatch, the gate, tools, secrets and what the instance can discover. A tag can grant a harness built-in, including a shell. Every carrier receives that capability, so the owner must restrict who gets the tag. A tagged mount supplies persistent storage, including memory.
6. **Multiple harnesses.** Each adapter owns its harness's launch, state, hooks and transcript handling. The core, daemon and permission model use the contract. Test both shipped adapters against it and document any isolation category a harness cannot provide. An adapter limitation must be visible to the operator.
7. **One configuration folder.** Keep operator decisions in text files under one root, including changes made through chat and the UI. Keep each person's files together. Validate changes before writing them. Store runtime history, tokens and run records separately. Giving an agent write access to the whole configuration folder gives it the operator's power.

### Network trade-off

Sandboxed agents have outbound access to the public internet and the home network by default. Keep loopback and the node's own addresses blocked. The operator can block local ranges with `egress_lan`. This lets an agent work with a home server without a separate network grant.

A prompt-injected agent can reach a home service that trusts callers on the local network. An agent that can read a secret it legitimately received can send that secret over the open network. The sandbox and a tag check do not prevent that disclosure. Prefer proxy injection where the agent only needs to use a credential. These are the risks the operator accepts in extending ADR-0125 to the home network.

### What changes in earlier decisions

- **ADR-0039 through ADR-0043.** Retire the proposed universal driver architecture, the per-user orchestrator and vault, mandatory temporary agents, the data-source round trip and the memory driver. Keep configured agents, temporary agents and the specific adapter contracts they need. A recipe can still launch a temporary agent. A tag can still mount a folder.
- **ADR-0004.** Keep points 1–4 and the operator decision and learning in point 6, subject to subsequent amendments. Withdraw the judge agent in point 5. When policy calls for a human decision, ask the operator directly. An unanswered request fails closed.
- **ADR-0075.** Keep the task model of work, completion criteria, owner and tags. Replace point 1's exception for built-ins. Tasks request tags and never need a second list of harness tools. Carry forward points 2–6 as the proposed basis for Phase 8, including external task storage. The task-source ADR must settle label trust, claiming and recovery before implementation.

### Several machines

Replace the mesh with independent installations sharing work through an external task system. Each installation keeps its people, agents, channels and permissions local and contacts the task system outbound. A person's connection identifies the owner. A machine takes work only when an agent or recipe for that person carries the required tags. A task tagged `heavy` can therefore run on the machine with a suitable recipe without naming that machine. Keep a local task source for a standalone installation.

## Consequences

The mesh can be removed before the shared task source ships. During that interval installations run independently. Phase 8 implements the retained task model through a common task-source contract. The permission model in Phase 5 and the rules for combining tag bundles in Phase 6 each need their own ADR. Record every replacement with a Superseded-by header on the earlier record and a reference in the index.
