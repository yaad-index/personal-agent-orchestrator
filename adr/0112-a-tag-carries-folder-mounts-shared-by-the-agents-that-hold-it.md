# ADR 0112: A tag carries folder mounts, shared by the agents that hold it

**Status:** Proposed (2026-12-19)

**Builds on:** 0065 (a tag is a named bundle an agent carries to gain a capability), 0068 (users and agents carry tags, a launch bounded by them), 0099 (an agent runs as its own uid in a mount namespace pao controls), 0006 (temporary agents), 0037 (per-agent run places pao sets up). **Relates to:** the planned "named agent" persistent-home work (track 2), whose persistence rationale this reshapes.

## Context

The planned "named agent" lifecycle class existed to give an agent a persistent home so durable resources (a repository clone, a shared data directory) survive across its runs. Tying the resource to an agent's lifecycle forces a new always-persistent agent class. A simpler model: make the durable resource belong to a TAG and mount it into whatever agent carries the tag, so the agent stays disposable while the resource persists on the tag. An agent already carries tags for capability (0065) and identity (0068); letting a tag also carry folder mounts is a natural extension of "what an agent gains by holding the tag".

## Decision

1. **A tag may carry a set of (folder, mode) mounts.** `mode` is read-only or read-write. A folder a tag names is bind-mounted into the home of any agent that carries the tag, at a path the tag names (by default under the agent's home).

2. **The mode is part of the tag, not a separate per-agent setting.** For example `data-rw` and `data-ro` are distinct tags over the same folder with different modes. The SAME folder may be read-write under one tag and read-only under another, and one tag may carry several folders. An agent's mounts are the UNION of its tags' mounts; if a folder is named by more than one of an agent's tags, the stronger mode (read-write) applies, since the operator granted that agent a read-write tag for it.

3. **A read-write mount is single-writer by default.** pao does not mount a folder read-write into a second agent while another agent holds it read-write; the operator may mark a tag's read-write folder as allowing concurrent writers, for a case like an always-on agent holding a folder while a one-off also needs it briefly. Single-writer is the default; concurrent read-write is an explicit opt-in.

4. **The concurrency hazard is stated, not hidden.** Concurrent writers to a shared folder, especially a git working tree, can corrupt it or lose writes. The concurrent-write opt-in moves the no-collision responsibility to the operator and the agents that share the folder; it does not remove the hazard. It fits narrow, non-overlapping work, not two agents editing the same tree.

5. **pao owns the mount lifecycle.** The mount is set up in the agent's mount namespace (0099) when the agent starts and carries the tag, and removed at teardown; a confined and an unconfined agent both get it, since pao controls the namespace either way. A leftover mount is cleaned up on teardown.

6. **A mount grants exactly the tag's access, no wider.** A bind mount preserves the source's ownership while the agent runs as its own uid (0099), so pao makes the mounted folder reachable by the agent's uid for the granted mode, a read-only mount readable and a read-write mount writable, without widening access beyond what the tag grants. The exact mechanism (an id-mapped mount, a chowned per-agent copy, or shared ownership) is the implementation's choice.

## What this ADR deliberately does NOT decide

- The exact mount-path convention, and whether a tag may place a folder outside the agent's home.
- The precise uid/access mechanism of point 6.
- How a single-writer wait interacts with dispatch and task priority (relates to #481): whether a second agent waits, is refused, or falls back to read-only.
- Whether a tag-mounted folder is the base for a per-task git worktree: that is the task-checkout half of the worktree model, deferred to that work.

## Consequences

- A durable resource (a repository clone, a shared data directory) belongs to a tag, so an agent stays disposable while its data persists; no new always-persistent agent class is needed for persistence.
- **This reshapes the planned named-agent work:** persistence becomes a tag property, so ephemeral agents plus tag-carried folders cover the worktree-per-task model (the persistent clone is a tag's folder; a per-task worktree is created within it or in the agent's own space). The named-agent class, if still built, is then only about an agent's run lifecycle, not about holding durable data.
- A folder's access is governed by which tag and mode an agent carries, reusing the existing tag-grant model (0065, 0068) rather than a new access path.
- Single-writer by default avoids the common corruption case; the concurrent-write opt-in is available, eyes-open, for the cases the operator accepts.
