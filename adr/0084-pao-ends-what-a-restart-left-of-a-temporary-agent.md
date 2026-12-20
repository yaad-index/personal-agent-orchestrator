# ADR 0084: pao ends what a restart left of a temporary agent

**Status:** Implemented, amended by ADR-0093

**Builds on:** 0051, 0006, 0007. **Amends:** 0051 point 2 (a temporary agent's session left by a restart is still never ended by pao on its own, but the operator ends it through pao; its working directory stays only while its session runs, and is harvested and removed once the session is gone). **Supersedes:** nothing.

## Context

A temporary agent is known only to the pao process that spawned it (ADR-0051 point 2). After a restart:
- its session is one pao has no record of, reported to the operator and left running;
- its working directory stays as it was.

Two things followed:
- **The name was blocked.** Spawning the same name again failed with "workdir already exists", since a workdir is never reused (ADR-0006 point 2).
- **Ending it took a hand-made command.** The only way to end the session was a multiplexer command typed by hand, and the workdir was then left for good, never harvested and never removed.

## Decision

1. **A temporary agent's session left by a restart is still never ended by pao on its own.** At start, pao reports it and leaves it running, as ADR-0051 point 2 has it. A restart or an upgrade ends no running temporary agent.

2. **The operator ends one through pao.**
   - `pao kill <name>`, chat's kill and the Agents page all end a temporary agent a restart left behind: a name pao has no agent of, whose workdir is under the temporary agents' root.
   - pao stops its session, if it still runs. It then harvests the workdir, as a kill does, and removes it once the harvest is complete.
   - Only the operator may. The agent's tags went with the process that spawned it, so no grant can name it.
   - The harvest carries no tags, and is the operator's alone to read.
   - A name with a session but no such workdir isn't a temporary agent pao spawned, and is refused as unknown.

3. **A workdir whose session is gone is reclaimed.**
   - At start, pao walks the temporary agents' workdirs. Each one that no agent of the node holds, and that no session runs in, is harvested and removed.
   - The same is done when the name is spawned again, so a session ended between starts doesn't block its name.
   - A workdir is removed only after a complete harvest. A partial harvest keeps the workdir, and pao says where it is and why.
   - A workdir an agent of the node holds, or one a session still runs in, is never touched.

4. **Spawning a name whose session still runs is refused, saying how to end it.** Nothing is harvested, removed or registered.

5. **The Agents page lists what a restart left.** It shows each name, whether its session still runs, and a button that ends it as point 2 does.

## Consequences

- No hand-made command is needed to end what a restart left, and its work is kept as a harvest.
- A restart still ends no running temporary agent. One left running keeps its name until the operator ends it, and pao says so.
- Taking a temporary agent back after a restart, as a configured agent is taken back, so that it keeps working under pao, is still undecided. That is the lasting record ADR-0051 deferred, and it is its own decision.
