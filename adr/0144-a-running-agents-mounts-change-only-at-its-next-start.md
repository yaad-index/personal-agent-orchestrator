# ADR 0144: A running agent's mounts change only at its next start

**Status:** Implemented

**Builds on:** 0112 (a tag carries folder mounts), 0116 (a mount tag may hold the agent's memory folder), 0120 (pao reloads its configuration in place; what an agent is started with applies at its next start, shown pending until then). **Amends:** 0112 point 6, and 0116 point 5 where it rests on it. **Relates to:** #1024.

## Context

0112 point 6 has pao take a folder back from a running agent at once when the agent loses the tag that mounts it: the folder is unmounted, or made read-only, inside the agent's namespaces while it runs. A folder a gained tag names, on the other hand, waits for the agent's next start, as does every mount change a reload makes (0120 point 5). So a running agent's mounts could change in one direction and not the other, and an operator was not told plainly which changes were waiting.

Taking a folder back live also reaches into a running namespace from outside. When that fails, the agent has to be stopped. A session that keeps writing to a path whose mount was taken away writes into its own home instead, which is why 0116 point 5 restarts an agent that loses its memory folder.

Nothing removed a mount point pao made in an agent's home once the agent ended, and there was no way to list the mounts or find what they left behind.

## Decision

1. **A running agent's mounts are set when it starts and never change while it runs.** A tag given to or taken from a running agent, by any route, or a tag's mounts changed in the configuration while agents carrying it run, changes nothing mounted in it. Any restart applies the change: a fresh restart, or one that resumes its conversation, since both build its sandbox again. The tag's other grants (tools, skills, access) still change at once.

2. **A waiting change is said.** The operator is told one line per affected mount, by the route that made the change (the tag change, the reload, the node tool's edit):
   - added: `Tag <tag> adds <folder> at <at>. <agent> is running, so the folder appears after its next restart.`
   - removed: `Tag <tag> was removed. <agent> keeps <folder> at <at> until its next restart.`
   - a mode change says which mode the agent keeps until its restart.

   It stays visible until a restart applies it: on the Agents page beside the agent's current mounts, in `pao mounts list`, and in the log.

3. **Until its restart the agent keeps what it holds.** A folder whose tag was taken away stays mounted, in its mode, and a folder it holds read-write alone stays held, so no other agent takes it read-write until the restart. This is a deliberate trade: for the rest of the session an agent can still reach a folder its tags no longer give. An operator who wants the folder gone now restarts the agent.

4. **An agent that ends releases every mount.** When it is stopped, killed or removed, pao lets go of its read-write holds and removes the mount points it made in the agent's home, each only while it is an empty folder; the bind ends with the agent's namespaces. pao never removes what is in a folder.

5. **Mounts can be listed and cleaned.** `pao mounts list` and the node tool `list_mounts` show every mount with its agent, tags, folder, place and mode, the changes waiting, and the leftovers no live agent owns. `pao mounts clean` and the node tool `clean_mounts` remove the leftovers, after showing what they will remove and asking (the CLI unless `--yes`; the tool through the node administration gate). pao checks for leftovers when it starts and reports what it finds.

## What this ADR deliberately does NOT decide

- Whether an agent that loses its memory folder's tag is still restarted at once (0116 point 5). It is, for now: the restart applies the waiting change.
- A way to take a folder back from a running agent without restarting it.

## Consequences

- An agent's mounts are the same for its whole session; changes in both directions wait for a restart and are said.
- Taking a tag away no longer cuts off a folder at once. The operator restarts the agent for that.
- pao no longer enters a running agent's namespaces to unmount or remount a folder, so a failure there no longer stops the agent.
- Mount points pao made do not pile up in agents' homes, and what is left from before is found and can be cleaned.
