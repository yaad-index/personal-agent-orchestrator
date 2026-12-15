# ADR 0104: A confined agent's shell runs, and reaches the hosts its tags name

**Status:** Proposed (2026-12-15)

**Builds on:** 0094 (permission modes), 0097 (an auto agent is confined), 0098 (`skip`), 0049 (the egress proxy), 0063 and 0064 (the shell parser, local Bash), 0074 (exec hosts on a tag), 0065 and 0012 (tags, the operator). **Amends:** 0094 (point 4's floor is replaced by point 3 below; its point 3, what a mode reaches, is unchanged). 0097 (point 3: the proxy also carries ssh, point 5 below). 0098 (`skip` is built as point 2 says; its point 5 no longer requires ADR-0099's separate uid, and the default-deny home of ADR-0097 is its fence). 0099 (it becomes hardening that `skip` does not wait on). **Supersedes:** nothing.

## Context

The confined agent the operator runs is too fenced to use. It has no shell (`Bash` is in its profile's `tools.disable`), because a shell under `auto` is held back to the operator whenever the parser cannot resolve a line, and ordinary work writes such lines: `python3 -I` stopped on "pao could not resolve ... interpreter option -I" and asked. Remote work on the operator's own hosts, which they need, is not possible at all: the confined network carries only `CONNECT` to port 443 on the profile's pass hosts (`internal/egress/egress.go`), and the agent's view of pao's home has no `~/.ssh`.

ADR-0098 already decided the answer for local work: `skip` stops reading the agent's commands, and the confinement is the fence. It was not built, because its point 5 waited on ADR-0099's per-agent uid. Meanwhile `auto` still enforces its ADR-0094 point-4 floor (`internal/gate/mode.go`, `floor` and `namesPaos`) by reading the command text, and that floor is not a fence: a resolved `curl` to a pass host already carries a readable file out unasked. The confinement of ADR-0097 is what actually holds a confined agent. It is deployed, and the agent the operator uses runs under it.

This ADR copies the two modes of the operator's coding agent: `skip` runs everything, and `auto` runs everything except a short list. It removes the parsing those two modes do. It also gives the shell one new reach, ssh to the hosts a tag names, and the reach is decided where the connection leaves and not by reading the line.

## Decision

1. **The mode's reach and the rules that come first are unchanged.** A mode still reaches only the agent's own tools and its own shell (ADR-0094 point 3). pao's tools, upstream tools, the exec tool and pao's control-plane actions are gated as they are today. A deny rule and an ask rule still bind first in every mode. A mode's allow is still never the operator's answer (`Via` `mode`).

2. **`skip` is built: the agent's own actions all run.** `core.Mode` gains `skip`, the loosest mode. Like `auto`, only the operator may confer it (ADR-0094 point 5), and it takes effect only in a session that started confined; otherwise it asks, as `auto` does (ADR-0097 point 4). A skip agent's shell line runs whether or not it resolves, and nothing else is checked.

3. **`auto` runs everything but a short deny-list, and no longer asks.** For an `auto` agent, an unresolved line no longer goes to the operator (the `act.Refused` branch in `gate.shell` moves below the mode). ADR-0094 point 4's floor is removed: the host crossing, privilege, wrapper, pao's places and this-network checks all go, with `namesPaos`, `under` and the `Paos` hook. In their place, a command is **refused**, with the reason, when it runs a program on the deny-list. Refused means not asked. The deny-list is `gate.auto_floor`: its `commands` and `tools` keep their config shape, but a match now refuses instead of asking. The default list holds the programs that destroy a disk or a host: `mkfs` and `mkfs.*`, `wipefs`, `fdisk`, `sfdisk`, `parted`, `dd`, `shutdown`, `reboot`, `poweroff` and `halt`. The list is checked against the commands the parser resolves, including those it follows into `ssh`, `sudo` and `sh -c`. For a line it cannot resolve, the list's names are checked as words in the line's text. This is a seatbelt against the agent's mistakes, not a fence (ADR-0063 point 4 still holds for what is a fence). The confinement is the fence.

4. **The confinement is the fence for `auto` and `skip` alike.** ADR-0097's default-deny home, its pid and network namespaces, and its masks over pao's places outside home (including `/run/user/<uid>` and `SSH_AUTH_SOCK`) are what hold a confined agent. `skip` ships on them; ADR-0099's per-agent uid is hardening, not a prerequisite. The residual is named here, not hidden. The agent shares pao's uid, so anything of that uid's that the view leaves visible is the agent's to change. And what the agent can read, its backend's own login included, it can send to a pass host. Both are already true of `auto` today.

5. **A tag may name ssh hosts, and the proxy carries ssh to them.** A tag gains `ssh: [address, ...]`, kept apart from its exec `hosts:`, so no existing exec tag widens to a shell. An address may take a `:port`, 22 by default. The confined agent's proxy accepts `CONNECT address:port` to such a host, as it accepts port 443 to a pass host today. Inside the view, pao gives the agent a read-only ssh config. The config sends every host through the proxy (a `ProxyCommand` that runs pao's own binary, already bound in), and its known-hosts file is pao's. The key the agent uses is served by an agent socket pao binds in, so the key itself is never in the view. What then runs on the host is the remote user's to bound. pao does not read it.

6. **A host no carried tag names is asked once, and the grant holds 30 minutes.** A `CONNECT` to port 22 on a host the agent's tags do not name is put to the operator by the gate's asker. The question names the agent and the host, and is answered for this once with allow or deny, as ADR-0103's form question is. An allow holds for that agent and that host for 30 minutes, kept in memory only. A deny, or no answer within the ask timeout, refuses the connection. Any other port, on any host not a pass host, is refused as today.

7. **The work ships in two slices, each judged on a real task.** Slice 1 is points 2 to 4, judged by the operator's agent doing ordinary local work with `Bash` on. Slice 2 is points 5 and 6, judged by the agent upgrading a service on one of the operator's hosts. The `ask` mode, its per-command parse and its "always" rules are unchanged, and so is the exec tool (ADR-0074). Whether the exec tool is still wanted once slice 2 is in use is decided then.

## What this ADR deliberately does NOT decide

- Whether `rm -r` belongs on the deny-list. The list matches program names, so adding `rm` would refuse every `rm`. A flag-aware entry would be a new mechanism, left until a real mistake asks for it.
- Reaching the operator's hosts by anything other than ssh, such as a host's own web port.
- Building ADR-0099. It stays accepted, as hardening.
- Turning `Bash` on for a given agent and choosing its mode. That is the instance's configuration, not pao's.

## Consequences

A confined agent gets a shell that runs what it is given. In `skip` nothing is checked; in `auto` only a short list of disk- and host-destroying programs is refused. On its own node, the agent's reach is what ADR-0097's confinement allows. The gate stops pretending to bound a line by reading it. The floor and its path resolution go from `internal/gate/mode.go`, and the unresolved-line question goes for these two modes. `ask` keeps all of it.

Slice 2 gives the agent the operator's hosts over its own ssh. The decision is made at the proxy, where the connection's destination is known exactly, and not in the command text. A host a tag names is open. Any other host is asked once, and the answer holds for 30 minutes. The cost is that once the agent is on a host, it can do what the remote user can, unread. The fence there is the remote account and its key, which the operator scopes.

This builds on ADR-0094 (modes), 0097 (the confinement that is now the fence), 0098 (`skip`, built here), 0049 (the proxy that now also carries ssh), 0063 and 0064 (the parser, kept for `ask` and as the seatbelt), 0074 (the exec tool, unchanged), and 0065 and 0012 (tags and the operator). It amends 0094 point 4, 0097 point 3, 0098 point 5 and 0099's standing as a prerequisite. It supersedes nothing.
