# ADR 0097: An auto-mode agent is confined, with a default-deny view of pao's home

**Status:** Proposed (2026-12-12)

**Builds on:** 0049, 0094, 0065, 0012, 0007, 0056, 0004. **Amends:** 0094 (its point-4 consequence: the hard fence behind the pao-places floor is namespace confinement with a default-deny home, not a separate OS user). **Supersedes:** nothing.

## Context

ADR-0094 gives an agent a permission mode; `auto` lets its own shell and tools run without a per-command question, with a floor that still asks (point 4), including a soft fence on writes to pao's own places. ADR-0094's consequence names the hard fence behind that floor as running an auto agent as a **separate OS user**, so the OS denies it pao's state whatever a command resolves to.

A separate OS user is costly where it is most needed. pao runs as an unprivileged user, so switching uid per agent, and creating a user per temporary agent at spawn, needs root (a sudoers rule or a root helper), plus a per-user copy of the backend credentials and shared-group permissions or ACLs on every socket, transcript, workdir, inbox and seed write. And the mask-list confinement pao has today always misses a path: an agent keeping pao's uid can still rewrite `~/.local/bin/pao` (swap the binary it next runs), `~/.config/systemd/user` (a hand-enabled unit runs unconfined next boot), and `~/.ssh/authorized_keys`, and read `~/.ssh`.

pao already confines a task-agent (ADR-0049): its pane runs in its own user, mount, pid and network namespaces, with no capabilities, so it cannot unmount the masks, and pao's processes and sockets are hidden. The hard fence ADR-0094 wants is this confinement, extended to auto agents and made **default-deny** over pao's home, which needs no root and is stronger than either a mask-list or a separate user for pao's files.

## Decision

1. **An auto agent runs confined (ADR-0049), with a default-deny view of pao's home.** Inside the confinement, a tmpfs is mounted over pao's home directory, and only what the agent needs is bound back in: the agent's working directory, its backend's own config and credentials directory, its inbox, and pao's gate and MCP sockets. pao's state, config, agents and profiles directories, the `pao` binary, and the dotfiles (`~/.bashrc`, `~/.config/systemd/user`, `~/.ssh`) are then simply **absent**, not masked, so nothing unlisted is reachable. This is as strong as a separate OS user for pao's files and needs no root.

2. **The home view is an allowlist, not a deny-list.** What is bound in is named; everything else is absent. A deny-list (the mask approach) always misses a path (the binary, a user unit, authorized_keys), and the miss is writable under pao's shared uid, so the fence has to be default-deny to hold.

3. **The network stays confined through the proxy.** An auto agent's network goes through pao's egress proxy and its pass list (ADR-0049), as the ADR-0094 floor already intends; the pass hosts are the profile's. A workflow that needs raw egress (a git push over ssh) is not available to an auto agent on this node until a later ADR adds a filesystem-only confinement mode; for now such a command asks. This makes the egress-credential concern of the ADR-0094 follow-up moot under confinement: a confined agent's network is the proxy's, so an injected credential is the proxy's to add, not a file the agent carries.

4. **A node that cannot confine fails closed: auto behaves as ask.** Where the host does not support unprivileged user namespaces, or the confinement probe fails, an agent set to `auto` runs as if it were `ask` (ADR-0094), and its state shows as "auto (unconfined, asking)" (ADR-0007, 0056) so the operator sees its auto is not in effect. `auto` never runs unconfined.

5. **Auto agents now; per-profile opt-in later.** Confinement is applied to every `auto` agent. Whether a non-auto agent may opt into confinement by its profile is a later decision; this ADR confines where ADR-0094 loosened.

## What this ADR deliberately does NOT decide

- A filesystem-only confinement mode that keeps the default-deny home but allows raw egress (point 3), for an auto agent that must reach the network outside the proxy; a later ADR.
- Extending confinement to agents that are not in `auto` (point 5).
- The exact bind list's mechanism and where a profile names extra binds; implementation, bounded by points 1 and 2.
- Whether a node without confinement should refuse to set `auto` at all rather than silently ask (point 4 chooses ask-with-a-visible-state).

## Consequences

An auto agent gets the blast radius of its own user on its own files, and nothing of pao's: the binary it runs, the deny rules, the tokens, the other agents' definitions and pao's own dotfiles are absent from its world, so it cannot swap the binary, widen its own mode, read a key, or enable a unit that would run unconfined. This is the hard fence ADR-0094 named, delivered by extending the confinement pao already has (ADR-0049) rather than by a separate OS user, so it needs no root on the node and no per-user credential copies, and it is stronger than the mask-list confinement task-agents have today because it is default-deny.

The egress-credential follow-up to ADR-0094 is subsumed: a confined auto agent's network is the proxy's. The cost is that `auto` now depends on the host confining: on a node that cannot, auto is not available and falls back to asking, visibly; and an auto agent cannot reach the network outside the proxy's pass list until a later ADR adds a filesystem-only mode, so a push-over-ssh workflow asks for now. This builds on ADR-0049 (the confinement it extends), 0094 (the mode whose hard fence it is), 0065 and 0012 (profile and operator), 0007 and 0056 (where the mode's state is shown); it amends ADR-0094's point-4 consequence (confinement, not a separate OS user) and supersedes nothing.
