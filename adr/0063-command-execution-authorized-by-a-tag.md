# ADR 0063: Command execution is authorized by a tag binding a host, a user and a parsed-command scope

**Status:** Proposed (2026-11-29)

**Builds on:** 0062, 0004, 0044, 0012, 0036 (point 2), 0037, 0060. **Amends:** 0004 (settles its deferred "how a denied action is surfaced back to the agent", and adds command parsing and matching to the gate) and refines 0062 / 0036 point 2. **Supersedes:** nothing.

## Context

ADR-0062 lets an authorized task run its in-scope MCP tools and its declared built-ins without the gate, but a declared Bash is treated as unbounded shell (ADR-0036 point 2, ADR-0062). A task whose job is to run shell commands on a host, often over ssh and sometimes with `sudo` (routine maintenance is the motivating case), is then all-or-nothing: either it carries unbounded shell, or every command asks and the task stalls when it runs unattended, since an unanswered question is a denial (ADR-0062, ADR-0004 point 3). Command execution needs authorization finer than unbounded Bash, carried by the task itself so it runs unattended, and still bounded by a deny. ADR-0004 also left open how a denied action is surfaced back to the agent so it stays actionable; this ADR settles that for every gated action.

## Decision

1. **A command grant is a tag binding a host, a login user, and a command scope.** Holding the tag lets an authorized task (ADR-0062) reach that host as that login user and run commands within the scope, unattended. Per-host granularity is expressed as distinct tags, so "full command access on host A, package-manager only on host B" is two tags with different scopes, and an agent reaches a host only by holding its tag. The login user is a specific, non-privileged user; a privileged or root user only where a tag names it. The grant is a capability like any other (ADR-0044), held and conferred by the operator who holds it (ADR-0012), and read afresh on every call (ADR-0062).

2. **Two fences, neither replacing the other.** The host's own account controls, what that login user is permitted to do on that host, bound the grant from below and are outside pao. pao's grant and its deny set are a second fence above: pao keeps a not-allowed set for commands the user *could* run but must not run unattended. A command must clear both.

3. **One parse-and-canonicalize package.** A single package turns any action, an MCP tool call or a shell command, into the structured canonical form the gate matches against; the matching logic lives in one place and nothing re-parses ad hoc elsewhere. A shell command parses into components: whether it is a privilege escalation (`sudo`), the binary, the subcommand, the flags, and the arguments. A rule matches on components (binary `apt`, any subcommand), and a wildcard is expressed at the component level, never as a string pattern over the whole command line.

4. **Chaining cannot smuggle a command past a match.** A command line holding shell separators (`;`, `&&`, `||`, `|`, command substitution, a redirection whose target is itself a command) parses into several commands, and each is checked independently against the scope; the parse is the guard, so no metacharacter blacklist is needed. A command line the parser cannot fully resolve is denied, never guessed.

5. **The nested remote command is authorized on its target.** An `ssh` invocation carries a command meant for another host inside a local one. The package recognizes the ssh form, binds it to the grant for that host and login user, and parses the **remote** command against that host's rules; the remote command is authorized as a command on its target host, never passed through as an opaque string argument of `ssh`. This is the crux of the model.

6. **Three effects, as ADR-0062 point 10.** A parsed command falls in one of three buckets: in scope, run unasked; denied outright, which binds the operator too (ADR-0062 point 10, ADR-0004); or asked of the operator through the timeout-then-deny path (ADR-0004, an unanswered ask is a denial). The deny set of point 2 is the deny bucket.

7. **An "always" answer for a script binds to the script's content.** When the operator answers "always" for a command that runs a script, the remembered allow is keyed on the script's content hash, which the canonical form of point 3 includes; the same script then reuses the allow without asking, while an edited script, being a different hash, is a different action and asks again. This holds for any task, attended or unattended, and is the policy-writeback path of ADR-0004 point 6 made content-addressed, so a standing allow cannot be inherited by swapped script contents. ADR-0062 point 10's ask-rule "always", which allows once and is not written back, is unchanged: that is the ask-rule case; this is the lookup-then-ask case.

8. **A denial carries its reason to the agent.** Settling what ADR-0004 left open, a denied action returns to the agent a specific and complete reason it can read, distinguishing at least a denial by an explicit rule, an ask that timed out, and a deny-by-default under uncertainty (fail-closed, ADR-0004 point 3), so the agent can report or adapt rather than face a bare "denied". This applies to every gated action, not only commands.

9. **Where the grants live.** The mapping from a tag to its (host, login user, allowed command patterns, deny set) is node configuration, beside the opt-in unattended tags and the policy rules (ADR-0062), and is the operator's to set.

## What this ADR deliberately does NOT decide

The concrete execution mechanism (whether pao gains a command-execution capability bound to the grant, or constrains an existing Bash built-in that itself invokes `ssh`); the connection and credential mechanics for reaching a host as a user (an ssh key is a secret, ADR-0037 / ADR-0053); the exact command-component schema and the grammar the parser accepts; and the wire shape of the reason in point 8. Each is implementation or a later ADR.

## Consequences

A task can be authorized to run a bounded set of commands on a host unattended without being handed a shell, and that authorization is a tag like every other capability rather than a special case. Both MCP tool calls and shell commands are canonicalized in one package and matched by one policy, so the gate has a single notion of "the action". A grant's blast radius is bounded below by the host's own account controls and above by pao's deny set; a swapped script re-asks; and a denied command tells the agent why it was denied. The cost is a real command parser that must stay correct, especially on the nested remote command, which is why the parse, not a pattern, is made the guard.
