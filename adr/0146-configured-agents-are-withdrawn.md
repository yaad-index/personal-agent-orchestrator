# ADR 0146: Configured agents are withdrawn; every agent starts from a profile

**Status:** Implemented

**Builds on:** 0065 (profiles are templates, agents are instances), 0121 (running and temporary agents are one launchable instance), 0136 (launch agents from profiles and tags). **Amends:** 0065 point 5 and point 7, where an instance may be listed in configuration; 0058 points 7 and 8 (an agent's log channel); 0130 point 2, where an unconfined configured agent may start on a node that cannot sandbox; 0142, where automatic resume is limited to configured agents and switched per configured name; 0051 and 0093 where they adopt a configured agent apart from a launched one. **Relates to:** #1020.

## Context

pao has had two kinds of agent. A configured agent is an instance listed in an agent file under `agents_dir`, loaded at start and kept until its file is removed. Every other agent is started from a profile, from the Agents page, a task, a channel, the CLI or pao's MCP, and is recorded so that it outlives a pao restart (0093, 0121 point 7).

Configured agents are not used, yet each feature that touches agents has had to decide what to do about them: some are scoped to them, some carry a second path for them, and a few skip the agents that are used. Automatic resume (0142) is one: it acts only on configured agents and is switched per configured name. 0121 point 2 already made an agent a dynamic instance that configuration never declares, and left a configuration-declared agent as possible future work. This ADR finishes that.

## Decision

1. **Every agent starts from a profile.** An agent is started from the Agents page, a task, a channel, the CLI or pao's MCP, as today, and is recorded and adopted across a pao restart as 0093 and 0121 point 7 set out. There is no second kind of agent, and no code, page, command or document tells one apart. What differs between agents is only what 0121 point 3 already sets: a task's one-off has end only.

2. **Agent files are refused, never migrated.** A configuration whose `agents_dir` setting is present, or whose agents directory (`agents/` beside `pao.yaml` by default) holds a `.yaml` file, does not load. `pao config check`, `pao run` and a reload refuse it with a message that names each file and setting to remove and says that every agent now starts from a profile. pao does not read, convert or start such an agent. An operator who wants one back starts it from a profile.

3. **Configuration names no agent.** A standing binding in `pao.yaml`, and a binding, stream or channel default in a person's `routes.yaml`, named a configured agent. They are refused like agent files, with a message saying to set the binding or default on the running agent instead. Standing bindings, streams and channel defaults set while pao runs, from chat, the CLI or the UI, apply to every agent. They are kept where pao keeps them today, and one whose agent is gone is dropped when pao next starts.

4. **What only an agent file could set goes with it.**
   - **A log channel** (0058 points 7 and 8) is withdrawn, with `pao log pause` and `resume`. An agent's output reaches a channel through its stream or a standing binding.
   - **`unconfined`** (0130 point 2, 0117 point 3) is withdrawn. Every agent is sandboxed; a node that cannot sandbox starts no agent and says why.
   - **An operator-chosen working directory and an assigned home** are withdrawn. pao provisions every agent's home (0121 point 4); anything an agent keeps comes in through a tag's mount (0112, 0116). The caches a configured agent kept across starts go with it.
   - **A mode and tags written into the agent's file** are kept by the agent's record instead, as a started agent's already are (0068, 0094).
   - **Editing agent files from the UI** is withdrawn. The profiles stay readable on the Templates page.

5. **Automatic resume covers every agent and is switched per profile.** 0142's checks run for every running agent with a stale tool connection, except a task's one-off, which has no restart (0121 point 3). `auto_restart.enabled` turns it on for the node, and `auto_restart.profiles` overrides it for the agents started from a named profile. `auto_restart.agents`, keyed by a configured name, is refused at load with a message pointing to `auto_restart.profiles`.

6. **What was seeded from agent files is not.** Upgrade-time operator grants seeded from configured agents, the conferral plan read from agent files, and shared logins labelled from an agent file's login owner are dropped. Each started agent already carries its owner, tags and login in its record.

## What this ADR deliberately does NOT decide

- A configuration-declared agent for a standing purpose. If a concrete need appears it is a new decision, and it is held to point 1: no feature gains a second path for it.
- Whether a log channel returns as a setting given when an agent is started.

## Consequences

- One kind of agent: features are designed, built and tested once.
- A node that still has agent files, `agents_dir`, agent-named routes or `auto_restart.agents` stops loading on upgrade until the operator removes them, and the refusal says what to remove. Its configured agents are not started; the operator starts what they need from a profile.
- A node that cannot sandbox can no longer run an unconfined agent.
- Automatic resume and standing bindings now reach the agents that are actually run.
