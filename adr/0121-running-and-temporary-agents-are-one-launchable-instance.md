# ADR 0121: running and temporary agents are one launchable instance

**Status:** Implemented

**Builds on:** 0065 (profiles are templates, agents are instances, tags are bundles), 0006 (temporary agents), 0078 (every agent belongs to a user and its launcher reaches it), 0092 (the operator may end an agent without collecting), 0085 (an agent owns the files of its working directory), 0033 (a provisioned working directory's settings are not loaded), 0023 (an agent's channel bindings), 0112 (a folder mounted into an agent that carries a tag), 0116 (an agent's memory folder on a mounted volume). **Amends:** 0092 (its collect, defined for a temporary agent as part of the end, is extended to operator-launched agents and separated from the end, point 3), 0112 (settles its open question of whether a tag may place a folder outside the agent's home: it may not, a mount goes inside the home, point 5), 0006 (its explicit end now covers every agent, not only a temporary one, point 3), 0051 (point 2 adopted only configured agents after a restart; a dynamic operator-launched agent is now adopted from pao's durable record of it, point 7). **Relates to:** 0041, 0084, 0093.

## Context

pao has grown two kinds of agent that do not look alike. A **running** agent is launched by its operator from the UI or the control CLI and is treated as a long-lived fixture. A **temporary** agent is spawned by a task, and the structure built around that path, an owned working directory, collection of its output on teardown, and an explicit end, is defined only for it (0006, 0084, 0092).

Two consequences follow. First, the operator-launched agent and the task-spawned agent are provisioned and ended differently, so the same questions (where does its home live, what is collected when it ends, how is it stopped for good) have two answers. Second, an operator-launched agent is treated as a single standing instance bound to its user rather than as one of several the user may or may not have, and in practice such an agent cannot always be ended, leaving the user with one they are stuck with.

0065 already says an agent is an instance of a profile. This ADR carries that through the whole lifecycle so that how an agent was launched no longer changes what it is.

## Decision

1. **An agent is a launchable instance, and that is the only kind.** Running and temporary name only **who launched it and its intended lifetime**, never its structure. An operator-launched agent is started from the UI, the CLI, or through pao's MCP by an agent acting on a person's request (where it holds the tools and the launch passes the gate, 0004/0005); a task-launched agent is started from a recipe. These two kinds are the whole set. Both have an owned home and share one collection mechanism. How each is controlled, and when its home is collected, differ by launcher; point 3 sets that out.

2. **A user owns zero or more agents, and none is special.** A user may have **no agent at all**. A user who wants one launches one; a second and further agents are allowed on the same terms, each subject to its budget, tags and access. No agent is a "main" instance bound to the user by being the first or the only one. A generic agent is a **dynamic instance** launched from a template (0065) and is **never declared in configuration**: it is launched from the UI by a person, through pao's MCP by an agent acting on a person's request where it holds the tools and the launch passes the gate (0004, 0005), or by the control CLI. An agent launched through the MCP this way is operator-launched on that person's behalf, not a third kind. (A configuration-declared agent for a specific standing purpose is possible future work, out of scope here.)

3. **The control surface differs by launcher, over the one shared mechanism.**
   - **An operator-launched agent (started from the UI, the CLI, or through the MCP on a person's behalf) has restart, stop and end.** Stop halts it **without ending it**, and a stopped agent can be restarted. Collection is the **owner's choice**: they may **collect a stopped agent's home without ending it** (0092's collect, decoupled from the end), and on end they choose whether to collect. The owner sets the agent's output channel at launch and may change it at any time (0023). Only its **owner** stops, restarts, or ends-without-collecting it; an end by another agent (0092 point 2's `kill_agent`) always collects. The owner is the person who launched it, or, for an MCP launch, the person whose request it acts on.
   - **A task-launched agent has end only**, and its home is **collected automatically on end** (0006, 0092). It has no operator stop or restart, and no separate collect. Stop is not pause: a task-launched agent keeps 0006 point 2's pause/resume unchanged.

   Either way an agent can be ended for good. Because a generic agent is a dynamic instance that configuration does not re-create (point 2), an ended agent does not come back on its own.

4. **An agent's home is pao-managed and is what gets collected.** pao provisions the home directory, owns it (0085, 0033), and collects it on end, unless an operator ends it without collecting (point 3). The home is pao's to place; it is not an agent's data store that outlives the agent.

5. **Persistent data comes in through tags as mounts, and a mount is never collected.** Anything the agent must keep across its life, or share, is attached through a tag as a mount (0112, 0116), mounted **inside** the home. A mount is the tag's, not the agent's: ending the agent collects the home around it and leaves the mount untouched. So the home (ephemeral, collected) and the mounts (persistent, not collected) are cleanly separated, whichever way the agent was launched.

6. **An agent whose home is inside a mount is non-conforming, and ending it never destroys mount data.** For such an agent (the inverse of points 4-5) the home sits within a tag's mount, so removing the home would delete data inside the mount. pao therefore **refuses to remove it on end**: it keeps the home in place and names where it is (as 0092 point 4 does for a kept home), and the agent is re-provisioned onto the conforming layout (migration). An end never deletes anything inside a mount.

7. **pao keeps a durable record of each dynamic agent and adopts it on start.** For at least each operator-launched agent, pao records enough (its owner, template, tags, home and control state) to **adopt it when pao restarts**, as 0051 point 2 does for a configured agent: its owner, its control surface (point 3) and its output binding are restored, so a restart or binary upgrade does not orphan it. The record is the agent's while it lives and is **removed when the agent is ended**, so an ended agent is not re-adopted. (Whether a task-launched agent is adopted the same way, or keeps 0084's reported-and-endable handling, is left open below.)

## What this ADR deliberately does NOT decide

- The UI and CLI launch flow for a second-or-later agent, and how a user's agents are listed.
- The recipe and template specifics a task uses to launch its agent (0041).
- Any change to multi-user access policy beyond "a user owns zero or more agents."
- The migration of an existing standing agent onto this model, which is an operational step, not a decision.
- How a non-conforming agent (point 6) is flagged and where the flag shows; part of the migration.
- Where a message goes when its user has zero agents (a routing policy).
- Whether a task-launched agent is adopted after a pao restart (point 7) or keeps 0084's reported-and-endable handling.
- A configuration-declared agent for a specific standing purpose; generic agents are always dynamic.
- Redirecting a task-launched agent's output to a chosen channel; a task answers on its launch channel (0079). Tracked in #557.

## Consequences

- One shared mechanism to build, test and reason about: provision a home, mount tags inside it, run, end, collect the home, leave the mounts. The running/temporary distinction narrows to a control-and-collection policy over that mechanism (restart/stop/end with optional collect, versus end-only with automatic collect), not two separate lifecycles.
- A user is never forced to hold an agent, and never stuck with one: zero is a valid state and every agent is endable.
- The home/mount split makes collection unambiguous, the home is always safe to collect because nothing persistent lives there; persistent state is always a mount and is always left alone.
- Existing standing agents provisioned with their home inside a mount (the inverse of point 4/5) are non-conforming and must be re-provisioned onto the new model (migration); point 6 keeps an end from destroying their mount data in the meantime.
- The build removes the configuration-**declared** generic-agent path (the standing generic-agent entries in config), not pao's ability to bring agents back after a restart: a generic agent exists only as a dynamic launch, and pao adopts a live one on restart from its durable record (point 7), while a specific-purpose config-declared agent stays possible future work.
