# ADR 0112: A tag carries folder mounts, shared by the agents that hold it

**Status:** Implemented, amended by ADR-0116 and ADR-0158

**Builds on:** 0065 (a tag is a named bundle an agent carries to gain a capability), 0068 (users and agents carry tags, a launch bounded by them), 0099 (an agent runs as its own uid in a mount namespace pao controls), 0006 (temporary agents), 0037 (per-agent run places pao sets up). **Relates to:** the planned "named agent" persistent-home work (track 2), whose persistence rationale this reshapes.

## Context

The planned "named agent" lifecycle class existed to give an agent a persistent home so durable resources (a repository clone, a shared data directory) survive across its runs. Tying the resource to an agent's lifecycle forces a new always-persistent agent class. A simpler model: make the durable resource belong to a TAG and mount it into whatever agent carries the tag, so the agent stays disposable while the resource persists on the tag. An agent already carries tags for capability (0065) and identity (0068); letting a tag also carry folder mounts is a natural extension of "what an agent gains by holding the tag".

## Decision

1. **A tag may carry a set of (folder, mode) mounts.** `mode` is read-only or read-write. A folder a tag names is bind-mounted into the home of any agent that carries the tag, at a path the tag names (by default under the agent's home).

2. **The mode is part of the tag, not a separate per-agent setting.** For example `data-rw` and `data-ro` are distinct tags over the same folder with different modes. The SAME folder may be read-write under one tag and read-only under another, and one tag may carry several folders. An agent's mounts are the UNION of its tags' mounts; if a folder is named by more than one of an agent's tags, the stronger mode (read-write) applies, since the operator granted that agent a read-write tag for it.

3. **A read-write mount is single-writer by default.** pao does not mount a folder read-write into a second agent while another agent holds it read-write; the operator may mark a tag's read-write folder as allowing concurrent writers, for a case like an always-on agent holding a folder while a one-off also needs it briefly. Single-writer is the default; concurrent read-write is an explicit opt-in.

4. **The concurrency hazard is stated, not hidden.** Concurrent writers to a shared folder, especially a git working tree, can corrupt it or lose writes. The concurrent-write opt-in moves the no-collision responsibility to the operator and the agents that share the folder; it does not remove the hazard. It fits narrow, non-overlapping work, not two agents editing the same tree.

5. **A mount tag requires a confined agent.** The mount is a bind into the agent's own mount namespace, which only a confined agent has; an unconfined agent runs directly on the node's filesystem with no private namespace, where a bind would touch the host, a read-only grant could not be enforced, and single-writer could not hold. Except as amended by ADR-0158, pao refuses to start an unconfined agent that carries a mount tag, naming the tag, and the operator either confines the agent or drops the tag. (An unconfined agent that needs a folder already sees the node filesystem; a mount tag is for giving a confined agent scoped access.) ADR-0158 permits direct access without a bind when every tag mount is referenced in the environment and allows concurrent writes, and the agent has no memory folder.

6. **pao owns the mount lifecycle.** The mount is set up when a confined agent starts carrying the tag and is removed when the agent no longer holds the tag or at teardown, at once, consistent with how a removed tag pauses a run (0068) and how a secret ends (0109); a leftover mount is cleaned up on teardown.

7. **A mount grants exactly the tag's access, no wider.** The mode is enforced by the bind-mount's own read-only or read-write flag inside the agent's namespace; the per-agent-uid model (0099) sharpens this when it is built, and until then the agent runs as pao's uid so the bind flag is the enforcement. A mount tag may NOT name a folder inside pao's own places (its state, config, or secret directories, which confinement hides from agents via its mount masks); such a tag is refused at config load, so a mount can never bind back in what confinement hides.

8. **The teardown harvester does not collect a tag-mounted folder.** A mount is the tag's durable resource shared across agents, not the agent's own produced output, so pao removes the mount before the harvest runs (point 6 ordering: unmount, then harvest), and the shared folder is never copied into the agent's harvest. Only the agent's own files are harvested.

## What this ADR deliberately does NOT decide

- The exact mount-path convention, and whether a tag may place a folder outside the agent's home.
- The precise uid/access mechanism of point 7 beyond the bind flag (the per-agent uid of 0099, an id-mapped vs chowned mount): settled when 0099's per-agent uid is built.
- How a single-writer wait interacts with dispatch and task priority (relates to #481): whether a second agent waits, is refused, or falls back to read-only.
- Whether a tag-mounted folder is the base for a per-task git worktree: that is the task-checkout half of the worktree model, deferred to that work.

## Consequences

- A durable resource (a repository clone, a shared data directory) belongs to a tag, so an agent stays disposable while its data persists; no new always-persistent agent class is needed for persistence.
- **This reshapes the planned named-agent work:** persistence becomes a tag property, so ephemeral agents plus tag-carried folders cover the worktree-per-task model (the persistent clone is a tag's folder; a per-task worktree is created within it or in the agent's own space). The named-agent class, if still built, is then only about an agent's run lifecycle, not about holding durable data.
- A folder's access is governed by which tag and mode an agent carries, reusing the existing tag-grant model (0065, 0068) rather than a new access path.
- Mounts are a confinement feature: only a confined agent can take one, and a mount can never re-expose pao's own hidden places (point 7), so the feature adds no path around confinement. An unconfined agent that needs a folder uses the node filesystem it already sees.
- Single-writer by default avoids the common corruption case; the concurrent-write opt-in is available, eyes-open, for the cases the operator accepts.
