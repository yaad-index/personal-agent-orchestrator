# ADR 0092: The operator may end a temporary agent without collecting it

**Status:** Proposed (2026-12-09)

**Builds on:** 0006, 0084, 0089. **Amends:** 0006 point 4 (a kill always harvests before it destroys: unless the operator asks it not to). **Supersedes:** nothing.

## Context

ADR-0006 point 4 makes a kill harvest a temporary agent's working directory before removing it, so nothing an agent made is lost to its teardown. For an agent that only looked things up, that harvest holds nothing worth keeping, and every end of it leaves one more harvest for the operator to delete by hand.

ADR-0089 lets the operator choose, at launch, whether an agent starts fresh or continues a harvest. Nothing lets them choose, at the end, whether a harvest is made.

## Decision

1. **The operator may end a temporary agent without collecting it.**
   - Its session is stopped and its runs ended, as a kill does. Its working directory is then removed, and no harvest is made. It is unregistered, and the operator is told that nothing was kept.
   - It is asked as `pao kill --no-collect`, `/pao kill <agent> --no-collect`, `collect=false` on the node's `DELETE /v1/temp/{name}`, the UI's **End without collect**, and from the master over the mesh.
   - A kill without it harvests, as before.

2. **Only the operator may ask it.**
   - Deleting a harvest is the operator's alone, as deliberate as the kill that made it. Ending without collecting loses the same work, so it is the operator's alone too.
   - An agent's `kill_agent` cannot ask it: an agent may end another, where its grants and the gate allow, but what that agent made is always harvested.
   - A node asked by the master to end an agent without collecting refuses it for anyone but the operator.

3. **A temporary agent a restart left (ADR-0084) may be ended without collecting it too**, by the operator, as it may be ended with a harvest.

4. **What can't be removed is kept.** A working directory an end without collecting cannot remove is kept, and the operator is told where.

5. **A task's one-off is still harvested when its task is over.** Its harvest is how what it made reaches the task's owner.

## Consequences

- An agent that only read leaves no harvest behind, if the operator says so as it ends.
- An end without collecting cannot be undone: what the agent made is gone. The UI asks before it.
- A node from before this change, asked by the master to end an agent without collecting, does not know to and harvests it: it keeps more, never less.
