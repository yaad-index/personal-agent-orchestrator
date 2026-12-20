# ADR 0116: A mount tag may hold the agent's memory folder, set automatically for any agent that carries it

**Status:** Proposed (2026-12-20)

**Builds on:** 0112 (a tag carries folder mounts, rw/ro, bind-mounted into any agent that holds it, confined-only, single-writer unless the operator opts into concurrent, the folder never inside pao's own dirs), 0110 (pao installs a Claude Code settings override on the agent through the adapter, without touching the operator's own settings), 0069 (an agent is prepared by a policy through its template's backend how-to), 0070/0065/0068 (a tag carries configuration to the agent; the tag model). **Relates to:** 0043 (pao's own memory driver, a different mechanism, see below), the named-agent persistence track, 0115. **Amends:** 0112 (a mount tag gains an optional memory-folder designation on one of its rw mounts).

## Context

An agent that learns, a reviewer or a coordinator, is worth little without memory that persists: a store that resets every run is not remembering. Claude Code has a native auto-memory (a `MEMORY.md` index plus one file per fact), and a setting, `autoMemoryDirectory`, that points it at a chosen absolute path for both reading and writing; a folder that merely sits in the working directory is not picked up unless the setting names it.

pao's agents are disposable one-offs (0006, 0041), so their working directory is gone after each run. The only durable place an agent has is a **mount** a tag carries (0112), which persists across the one-offs that hold the tag and is kept in sync (a git-synced volume). So an agent's persistent memory belongs in a mounted folder, and the operator should not have to wire the path on each agent. The operator's own words frame it: the folder he chooses to persist IS the agent's identity, so it must live where identity can persist, a tag, not an ephemeral recipe.

This ADR makes a mount tag able to carry the memory folder, and pao set the backend's auto-memory to it automatically for any agent that holds the tag. It uses the backend's native auto-memory, not pao's own memory driver (0043), which is a different, more structured store and is not required or used here.

## Decision

1. **A mount tag may designate a folder on one of its rw mounts as the agent's memory folder.** Beyond carrying the mount (0112), the tag names a subfolder of that mount to serve as the agent's auto-memory directory. The designation is a property of the existing mount tag, not a separate tag.

2. **pao sets the backend's auto-memory to that folder automatically, for any agent that carries the tag.** For the Claude Code backend, pao sets `autoMemoryDirectory` to the mounted folder's path through the adapter's settings override (0110), so the agent reads and writes its memory there with no per-agent configuration. Because the folder is on a persistent mount, the memory survives every disposable one-off that holds the tag. (The build must confirm the adapter-set `autoMemoryDirectory` is honoured for an unattended agent with no workspace-trust prompt, since Claude Code treats a folder memory directory as a trust item.)

3. **Only a rw mount may carry the memory designation.** Memory is read and written, so the mount must be read-write (0112); an ro mount cannot be a memory folder, and a tag that puts the memory designation on an ro mount is refused at load.

4. **At most one memory folder may apply to an agent, enforced wherever the agent's tag set is formed, not only at load.** Claude Code takes a single memory directory, so an agent may be subject to only one memory-designating tag. An agent's effective tags are dynamic (0068: read afresh, settled for a one-off at dispatch from its recipe and task tags, extendable by a spawn, and changeable at runtime), so the conflict is caught at each point the tag set is assembled or changed, not at config load alone: a **dispatch or spawn** whose combined recipe, task or extra tags would give the agent two memory folders is **refused with the reason, and the task waits** rather than running; a runtime **`pao agent tags --add`** that would add a second memory folder is **refused**; and a conflict a single recipe or profile already carries statically is **caught at load**. The operator resolves it by carrying only one memory-designating tag. This is the precise form of "just one of them", enforced at each point and never a silent guess.

5. **The memory mount follows 0112's write rules, and the concurrency hazard is the operator's to accept.** A memory folder is single-writer by default (0112): one agent holds the tag read-write at a time. If the operator opts into concurrent writers (0112), several agents share one memory folder at once and carry the same git-tree write-contention hazard 0112 names, now over memory; pao states it and the operator owns the choice. Confinement is still required (a mount tag requires a confined agent, 0112/0097), and the folder still may not be inside pao's own dirs (0112). The memory subfolder must also resolve **inside** its mount: a designation that escapes by `..`, an absolute path, or a symlink out of the mount is refused at load. And if an agent **loses its memory-designating tag mid-session**, 0112 unmounts the folder, so the still-running session's further memory writes land on a path that is no longer the mount and are lost; pao restarts such a session so its memory re-resolves (the build states this).

6. **The persistent memory folder is the durable identity of a disposable agent.** Because the memory on a persistent mount is what an agent carries across its ephemeral instances, a memory-mount tag is, in effect, that agent's identity, which is the named-agent-through-tags direction 0112 set (a durable resource belongs to a tag, not an agent-owned home).

7. **This uses the backend's auto-memory, not pao's memory driver (0043).** 0043's driver is a separate, tag-keyed-namespace store pao manages; it is unaffected by this ADR and not used here. This ADR relocates the backend's own native auto-memory onto a persistent mount, which is the simpler path and the one the operator wants now.

## What this ADR deliberately does NOT decide

- The exact config shape of the memory designation (for example `memory: <subfolder>` on a mount, or a separate key); the build's choice, bounded by points 1 to 4.
- How a backend other than Claude Code relocates its memory. `autoMemoryDirectory` is a Claude Code setting; another backend's equivalent, or the absence of one, is that backend's how-to (0069) and is not decided here.
- Any change to pao's memory driver (0043), which stays as it is and is not used by this mechanism.
- Claude Code's own auto-memory behaviour and load limits (for example that only the head of `MEMORY.md` loads at session start); those are the backend's and are not pao's to set, beyond pointing the directory.
- The git-sync of the mounted volume itself, which is the operator's setup on the volume (as the vault's station sync is), not a pao mechanism.

## Consequences

- An agent's memory becomes persistent and automatic: the operator designates a memory folder once on a mount tag, and every disposable agent that carries the tag reads and writes its memory there with no per-agent wiring. A reviewer's accumulated lessons survive across one-offs.
- Memory lands on the same persistent, git-synced volume the tag already mounts, so it is backed up and versioned with the rest of that volume, and the folder-is-identity framing is made real: the tag carries the agent's durable self.
- The one-memory-folder-per-agent rule is fail-closed (refused at load on a conflict), consistent with the exception-free, operator-owns-the-tradeoff posture of 0112; the operator never gets a silent guess about which folder is the memory.
- This is the backend's native auto-memory relocated, so it needs no new store and does not touch pao's memory driver (0043); a later move to that driver, or to another backend, is free to happen behind the same tag.
- Amends 0112 only by adding the memory designation to a mount tag; the mount model, its confinement requirement, its write rules and its lifecycle are unchanged.
