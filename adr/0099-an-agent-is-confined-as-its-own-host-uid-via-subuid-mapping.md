# ADR 0099: An agent is confined as its own host uid via subuid mapping

**Status:** Proposed (2026-12-13)

**Builds on:** 0097 (an auto agent is confined; this is the separate-OS-identity hard fence it deferred, the work tracked as #414), 0049 (credential injection), 0094 (permission modes), 0098 (`skip` requires this confinement), 0065 (a tag/profile carries the agent's shape), 0012 and 0007 (the operator). **Amends:** 0097 (its point-5 confinement and its Consequences deferred a separate OS user and said a default-deny home is as strong as one; for the privilege and ownership axis that is superseded here: the hard fence is a per-agent host uid from pao's subordinate-uid range, composed with 0097's default-deny home). **Supersedes:** nothing.

## Context

ADR-0097 confines an `auto` agent with a default-deny home over a mount namespace, and deliberately did not give the agent a separate OS identity: within its namespace the agent still runs as pao's own user. That leaves no uid boundary, so the separation rests entirely on the mount view, and the agent shares a uid with pao's daemon and its other agents. ADR-0098's `skip` mode stops the gate inspecting the agent's commands and therefore **requires** a real OS boundary, not a filesystem view, as its fence. #414 asked for that separate OS identity; the open question was the mechanism.

Two mechanisms were weighed. Real OS accounts (`useradd`) plus a root helper or sudoers rule to launch agents as them needs root **at runtime** and a dynamic-account scheme for temporary agents. Subordinate uids, the rootless-container mechanism, need root only **once** at node setup and none at runtime. The operator chose the subordinate-uid mechanism.

## Decision

1. **An agent runs as its own distinct host uid, from pao's subordinate-uid range.** pao maps uids with `newuidmap`/`newgidmap` into the agent's user namespace, where pao is namespace root, drawing the agent's host uid from the `/etc/subuid` (and `/etc/subgid`) range allocated to pao's user. No new OS account is created; the identity is a subordinate uid. This runs inside the namespaces ADR-0097 already uses (mount, pid, network).

2. **The node prerequisite is one-time and needs root once; runtime needs none.** The node must have the `uidmap` tools (`newuidmap`/`newgidmap`), an `/etc/subuid` + `/etc/subgid` range for pao's user, and `kernel.unprivileged_userns_clone` enabled. Those are set once by the node's administrator. After that pao maps and drops privilege with no further root. pao refuses to start an agent whose mode or arrangement requires this confinement when the prerequisite is missing, naming what is absent, rather than running it unconfined.

3. **pao owns and hands over the agent's files as the agent's uid.** As root within the agent's user namespace, pao chowns the agent's working directory and the injected copy of its backend credential (ADR-0049) to the agent's host uid, then drops to that uid to launch the agent (`setpriv --no-new-privs`). pao's own state (its 0700 directory holding the policy and the agent tokens), its config, and its agents' and profiles' files are owned by pao's user and are unreadable and unwritable by the agent's uid. The agent cannot signal pao's processes or read their `/proc/<pid>/environ`, and privilege escalation (`sudo`) gains it nothing.

4. **Each agent gets a distinct uid, temporary agents included.** Two agents drawn from the range never share a uid, so one agent cannot read another's files or reach its processes. A temporary agent takes a uid from the range for its life and it is freed when the agent ends.

5. **This is ADR-0097's hard fence, and it composes with the default-deny home.** The mount-namespace home view (0097) and this uid boundary are both in force: the view hides pao's places from sight, the uid denies them by permission even where a path is reachable. Together they are what `skip` (ADR-0098 point 5) requires and what `auto`'s pao-places floor rests on at the OS level rather than at the parser.

## What this ADR deliberately does NOT decide

The bookkeeping of which uid an agent gets and whether a freed uid is reused (implementation). The per-backend detail of launching under the mapped uid. The network-namespace specifics, which stay with ADR-0097. Whether any given node carries the prerequisite: that is the operator's per-node setup, and a node without it runs the weaker home-only confinement for `auto` and cannot offer `skip`.

## Consequences

pao gets a real privilege-and-ownership boundary per agent without creating OS accounts and without any runtime root, resting on the same kernel user-namespace and subordinate-uid machinery that rootless containers use. The cost is the one-time per-node root setup (install the `uidmap` tools and add a subuid range); where it is absent, `auto` still works with 0097's home-only confinement and `skip` is simply refused (ADR-0098 point 5). Because the boundary is the OS, not the gate, it holds for commands the gate never reads, which is precisely what makes `skip` safe. An agent that reads untrusted input now has a uid fence around it, so a hostile input that runs code reaches only that agent's own uid and namespace, not pao or its siblings.
