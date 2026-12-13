# ADR 0099: An agent is confined as its own host uid via subuid mapping

**Status:** Proposed (2026-12-13)

**Builds on:** 0097 (an auto agent is confined; this is the separate-OS-identity hard fence it deferred, the work tracked as #414), 0049 (credential injection at the proxy), 0094 (permission modes), 0098 (`skip` requires this confinement), 0065 (a tag/profile carries the agent's shape), 0012 and 0007 (the operator). **Amends:** 0097 (its point-5 confinement and its Consequences deferred a separate OS user and said a default-deny home is as strong as one; for the privilege and ownership axis that is superseded here, the hard fence is a per-agent host uid from pao's subordinate-uid range, composed with 0097's default-deny home). 0049 (its point-6 reasoning that agents share pao's uid no longer holds for an agent this ADR confines; where this is in force each agent has its own uid). **Supersedes:** nothing.

## Context

ADR-0097 confines an `auto` agent with a default-deny home over a mount namespace, and deliberately did not give the agent a separate OS identity: within its namespace the agent still runs as pao's own user, sharing a uid with pao's daemon and its sibling agents. ADR-0098's `skip` mode stops the gate inspecting the agent's commands and therefore **requires** a real OS boundary, not a filesystem view, as its fence. #414 asked for that separate OS identity; the open question was the mechanism, and the operator chose subordinate uids (the rootless-container mechanism): root once at node setup, none at runtime, over `useradd` accounts plus a runtime root helper.

The mechanism is only half the ADR. Giving the agent a foreign uid changes what pao's own daemon can touch, because today it reads and removes the agent's files (transcripts for context/compaction, harvest copy-out, working-directory removal, inbox writes, skill delivery) as the same user that wrote them. And it does not by itself make pao's places unreadable: on current `main` the profiles directory is created `0755` with `0644` files (`internal/daemon/profiles.go`), so "the agent cannot read pao's places" is a change this work must make, not a fact today. This ADR has to say how pao keeps its reach and how the boundary is actually established.

## Decision

1. **Scope: an agent this ADR confines is one ADR-0097/0098 confine** (an `auto` or `skip` agent). An `ask` agent the gate inspects per command is out of scope here; its separation is the gate, not a uid. Where this confinement is in force, ADR-0049 point 6's shared-uid assumption no longer holds (Amends).

2. **A confined agent runs as its own distinct host uid, from pao's subordinate-uid range.** pao maps uids with `newuidmap`/`newgidmap` into the agent's user namespace, where pao is namespace root, drawing the agent's host uid from the `/etc/subuid`/`/etc/subgid` range allocated to pao's user. No OS account is created. This runs inside the namespaces ADR-0097 already uses (mount, pid, network).

3. **The node prerequisite is a capability, probed, set once with root; runtime needs none.** The node must be able to create unprivileged user namespaces and map a uid range: pao probes for that capability directly (not for one distro's sysctl name) plus the `newuidmap`/`newgidmap` tools and a subuid/subgid range for pao's user. These are set once by the node's administrator. pao refuses to start an agent whose mode requires this confinement when the probe fails, naming what is absent, rather than running it unconfined.

4. **pao chowns the workdir, not a credential.** pao makes the agent's working directory `0700` and chowns it to the agent's host uid, then drops to that uid to launch the agent (`setpriv --no-new-privs`). The backend credential is **not** copied to the agent: ADR-0049 injects it at pao's proxy, so the agent never holds it, and a per-agent copy would be exfiltratable and would go stale on rotation.

5. **pao keeps its reach by re-entering the agent's namespace, where it is root.** Because pao is root of the agent's user namespace, to read a transcript, copy out a harvest, deliver a skill, write the inbox, or remove the working directory, pao re-enters that namespace and acts as root there. So a workdir owned by the agent's uid does not shut pao's daemon out, and no chown-back at end of run and no shared setgid group is needed.

6. **The boundary is file modes pao enforces, not assumes.** At start pao checks that its own places (its state, config, profiles and agents directories) deny group and other, and tightens them if not, since today they do not (point in Context). Each agent's workdir is `0700` under its uid, and each agent gets a private `/tmp` and `/dev/shm`. pao's 0700 state holding the policy and the agent tokens is then unreadable and unwritable by an agent's uid.

7. **The agent's own gate token reaches it in its environment, not from pao's state.** The per-agent token (`PAO_AGENT_TOKEN`) is passed in the agent's launch environment, never a file in pao's 0700 state the agent would have to read. Optionally the gate socket authenticates its caller by `SO_PEERCRED`.

8. **A uid is distinct per agent and not reused early.** Two agents never share a uid (temporary agents included), so one cannot reach another's files or processes; a uid is not reused until pao has removed everything that uid owns. Hiding pao's own processes is **not** new here, ADR-0097's pid namespace (`CLONE_NEWPID`) already does that; the distinct uid is defense in depth for where a pid is nonetheless reachable, not the first fence.

9. **This is ADR-0097's hard fence, composed with the default-deny home.** The mount-namespace home view hides pao's places from sight; the uid denies them by permission even where a path is reachable. Together they are what `skip` (ADR-0098 point 5) requires and what `auto`'s pao-places floor rests on at the OS level rather than at the parser.

## What this ADR deliberately does NOT decide

The bookkeeping of which uid an agent gets and the freed-uid pool (implementation). The per-backend detail of launching under the mapped uid, and the exact migration that tightens the existing `0755`/`0644` modes. The network-namespace specifics, which stay with ADR-0097.

## Consequences

pao gets a real privilege-and-ownership boundary per confined agent without OS accounts and without runtime root, on the same kernel user-namespace and subordinate-uid machinery rootless containers use, and keeps its own reach by entering the namespace it is root of. The cost is the one-time per-node capability setup; where it is absent, `auto` still runs with 0097's home-only confinement and `skip` is refused (ADR-0098 point 5). Because the boundary is the OS, not the gate, it holds for commands the gate never reads, which is what makes `skip` safe, and an agent reading untrusted input now reaches only its own uid and namespace, not pao or its siblings. The work is more than the mapping: pao must tighten its own file modes (they do not deny the agent today), give each agent private scratch, re-enter the namespace for every file hand-off it already does, and manage a uid pool, all of which this ADR commits to.
