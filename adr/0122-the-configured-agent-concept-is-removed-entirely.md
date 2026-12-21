# ADR 0122: the configured-agent concept is removed entirely

**Status:** Proposed

**Builds on:** 0121 (running and temporary agents are one launchable instance), 0065 (profiles are templates, agents are instances). **Amends:** 0121 (withdraws its note that a configuration-declared agent for a specific standing purpose is "possible future work", and the matching item in its NOT-decided list; the configured-agent concept is removed entirely).

## Context

0121 made every generic agent a dynamic launchable instance and left one door open: a configuration-declared agent for a specific standing purpose, as "possible future work". That door is now closed. The configured-agent concept is deprecated and removed entirely, from the configuration and from the code, with no reserved future case.

## Decision

1. **The configured-agent concept is removed entirely.** No agent is declared in configuration. pao holds no configuration entry that is an agent, and the code paths that read, restored, or managed such entries are removed. There is no reserved future case for a configuration-declared agent.

2. **An agent is only ever a dynamic launchable instance (0121), unconditionally.** The one kind of agent is the dynamic instance launched from a template; configuration is never a source of agents.

3. **Adoption after a restart is unaffected.** 0121 point 7 stands: pao re-adopts a live agent from its **durable per-agent record**, which is not a configuration entry. This ADR removes configuration as a source of agents, not that record.

## Consequences

- The build deletes the configured-agent code and its configuration schema outright; no carve-out remains.
- The canon no longer holds an open door to a configuration-declared agent, so nothing re-introduces the concept by precedent.
- Everything else in 0121, the unified lifecycle, the per-launcher controls, the home/mount model, and adopt-on-restart, is unchanged.
