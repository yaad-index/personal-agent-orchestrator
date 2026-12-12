# ADR 0093: A temporary agent outlives a pao restart

**Status:** Proposed (2026-12-12)

**Builds on:** 0051, 0006, 0079, 0084. **Amends:** 0051 point 2 (a temporary agent with a live session is taken back, not only reported) and 0084 (what it says of a session pao has no record of now holds only for one with no record). **Supersedes:** nothing.

## Context

ADR-0051 takes a configured agent back after a restart: its session outlived pao, and its profile is in the node's configuration, so pao knows it again. A temporary agent is built when it is spawned, and was known only to the pao process that spawned it. After a restart its session ran on, but pao had no record of it:
- it took no messages, and its output reached no channel;
- a channel it answered on (ADR-0079) went back to the agent it took the channel from;
- its name was blocked until the operator ended it (ADR-0084), and its harvest was the operator's alone, as its tags were gone.

ADR-0051 left the lasting record of a temporary agent to its own decision. This is it.

## Decision

1. **pao keeps a record of each temporary agent while it exists.**
   - The record holds the agent's profile as its spawn built it, and what pao tracks of it beyond the profile: its recipe, the channel it was launched onto, the channel it answers on, who launched it and when.
   - It is kept in pao's state, readable by the node user alone, before the agent's session starts. A spawn whose record cannot be kept is refused and undone, so no session runs that a restart would lose.
   - A change to the tags the agent carries is kept in its record before it applies, and refused if it cannot be. A restart never gives back a tag taken away.
   - The record goes when the agent ends.

2. **On start, pao takes back every recorded temporary agent whose session still runs,** as it takes back a configured agent (ADR-0051 point 2).
   - It is registered as it was, with its tags, its user and its launcher, who reaches it as before (ADR-0078). Its transcript is followed from where it stands, and its token is kept (ADR-0051 point 3).
   - Its output is bound to its channel again.
   - A channel it answers on stays its own: the channels a launched agent took are given back only after the agents a restart keeps are taken back.
   - Its name stays its own. It is ended as any temporary agent is, by its kill, which harvests it.

3. **A task's one-off is taken back too, and what it held in the old process is gone.** Its task goes on and ends as before. A one-off behind the egress plane has no proxy any more, so it reaches nothing outside its namespace, and a credential injected for it or a secret put in place for its run is gone with the old process (ADR-0049, ADR-0036). pao does not reopen them.

4. **A recorded agent whose session ended while pao was down is harvested at start** with its recipe and tags, so its harvest is read as its kill's would be, and its working directory is then removed as ADR-0084 point 3 says. Its record is dropped. A record naming nothing left, no session and no working directory, is dropped too.

5. **A session with no record is what ADR-0084 says.** One a pao before this decision spawned, or one that could not be taken back, is reported, left running, and ended by the operator through pao, its harvest the operator's alone.

## What this ADR deliberately does NOT decide

- Reopening a one-off's egress proxy, or putting its run's secrets back, after a restart.
- Whether a temporary agent had ever been given a message, and when it was last active: these are not kept, so after a restart its status flag starts again from its launch time.
- A restart of the multiplexer server or of the host, which still ends every session (ADR-0051).

## Consequences

- Deploying pao, or a restart for any reason, no longer costs a temporary agent its place: it keeps its conversation, its channel and its name, as a configured agent does.
- "Left by a restart" now lists only sessions from a pao before this decision, or ones that could not be taken back.
- pao's state holds one more document, the temporary agents' records, readable by the node user alone.
- Rolling back to a pao before this decision takes no temporary agent back: each is left by the restart, as ADR-0084 says, and ended through pao.
