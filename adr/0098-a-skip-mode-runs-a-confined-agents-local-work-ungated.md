# ADR 0098: A skip mode runs a confined agent's local work ungated

**Status:** Proposed (2026-12-13)

**Builds on:** 0094 (permission modes), 0097 (an auto agent is confined), 0063 and 0064 (the shell parser and local Bash), 0004 (the gate), 0062 (read afresh per call), 0065 (carried by a profile or a tag), 0012 (who may set it), 0049 (confinement substrate). **Amends:** 0094 (adds a fourth mode, and lifts its point-4 floor that holds back a shell line the parser cannot resolve, for this mode only). **Supersedes:** nothing.

## Context

Under `auto` (ADR-0094), the gate still holds back any local shell line it cannot fully resolve: ADR-0094's point-4 floor refuses an unresolved line rather than guess at it, as ADR-0063 point 4 requires ("a construct the parser cannot fully resolve is denied, never guessed; no metacharacter blacklist"). That principle is sound and stays. Its cost is that an agent doing ordinary local work writes shell the parser does not resolve, a leading variable assignment, a loop, an unquoted glob, a heredoc piped to an interpreter, and each one is held back to the operator.

For a trusted agent the operator is present for, the effect is that a single piece of work costs several approvals in a row. Measured on a real research agent: roughly three prompts per request. The operator's bar for a usable trusted agent is **at most one prompt per twenty minutes of the agent's active work**, and the current behaviour is far past it, which makes the mode not worth using.

Two fixes were weighed and set aside. Teaching the parser each unresolved shape is whack-a-mole and cannot cover an opaque interpreter invocation (`python3 -I - <<EOF …` runs code the gate cannot read) or a glob (its matches are run-time filesystem state); it remains a worthwhile but partial win for `ask`/`auto`. A metacharacter denylist over unparsed text is ruled out by ADR-0063 point 4: a blocklist is defeated by command chaining, the weakness pao deliberately avoided.

What is missing is an explicit per-agent choice to stop gating the agent's own local work, made safe not by inspecting each command but by the agent's **confinement** (ADR-0097): the boundary moves from the parser to the operating system.

## Decision

1. **An agent may carry a fourth permission mode, `skip`,** alongside `ask`, `auto` and `plan` (ADR-0094 point 1). It is set the same way: by the operator who holds the agent (ADR-0012), carried by a profile or a tag so a bundle of trusted agents share it (ADR-0065), read afresh on every call (ADR-0062). The default stays `ask`; an agent with no mode set is unchanged.

2. **In `skip`, the agent's own local actions run ungated.** Its own tool calls and its own shell (the Bash built-in, ADR-0064 point 1) run with no per-command resolution requirement, no judge, and no question. This lifts, for this mode only, ADR-0094 point 4's rule that an unresolved shell line is held back: a line the parser cannot resolve still runs. So local Bash never prompts.

3. **`skip` reaches only the agent's own local actions, exactly as a mode does under ADR-0094 point 3.** It is not a grant and not operator authority. It does not reach, and leaves gated exactly as today: the **exec tool** (ADR-0064), a tool pao calls with **pao's own credential**, and pao's own **control-plane** operations (spawning an agent, making an operator task, firing a trigger). A `skip` allow is recorded as its own decision, **never as the operator's answer** (the `Via == "operator"` / `OperatorAnswered` check keeps its meaning), so it can never stand in for the operator's authorization of a task or a trigger.

4. **The deny and ask rules still bind.** As under every mode (ADR-0094 point 2), a deny rule and an ask rule come first. An operator who wants one specific thing always held back for a `skip` agent writes an ask rule for it; `skip` does not override that.

5. **The boundary is the agent's confinement, and `skip` hard-requires it.** Because the gate no longer inspects a `skip` agent's local commands, the limits that `auto`'s floor and the parser used to enforce on the command text, not reaching another host, not escalating privilege, not writing pao's own places, must instead be enforced by the operating system around the agent. That confinement is the **separate OS user and network confinement** of the auto-confinement work (built on ADR-0097's default-deny home); it lands **before** `skip` ships, and `skip` depends on it. **pao refuses `skip` for an agent that is not so confined** — there is no operator-acknowledgement escape hatch, because ungated local execution outside a real OS boundary is a trusted agent running anything as pao's own user, and an agent that reads untrusted input (a pulled repository, a web page, a document) could then be steered into running attacker-chosen commands. The default-deny home alone is not enough for `skip`; the separate OS user is the required fence.

6. **Success criterion.** A trusted, confined agent in active local work receives **at most one prompt per twenty minutes**, and zero for local shell. This is the bar the mode is measured against.

## What this ADR deliberately does NOT decide

The implementation detail of how pao checks that an agent is confined before it permits `skip` (that `skip` requires the separate-OS-user confinement, and is refused without it, is decided in point 5; the mechanism of the check settles with the auto-confinement work). The UI label and wording for the mode (it joins the control shipped for ADR-0094). Whether the parser also learns to resolve a literal leading assignment as a separate, smaller win for `ask` and `auto` (a follow-up, independent of this mode). The per-backend detail of what counts as the agent's "own local action" beyond the Bash built-in.

## Consequences

A trusted agent the operator is present for, or one confined tightly enough to be left alone, does its local work without interruption, which is what makes it worth running at all; the operator sets `skip` per agent and narrows it again by lowering the mode or adding an ask rule. The honest cost is that the gate no longer reads a `skip` agent's local commands, so the agent's blast radius is whatever its confinement allows and nothing smaller: a weak confinement under `skip` is a trusted agent running anything as pao's user, which is why point 5 ties the mode to ADR-0097 and, for untrusted input, to the separate-OS-user fence. The resolve-or-deny principle (ADR-0063 point 4) is untouched for `ask` and `auto`; `skip` does not add a blacklist, it removes inspection in favour of an outer boundary. Because a mode is carried by a tag or profile (ADR-0065), `skip` can be given to a bundle of trusted agents at once, which is also the care needed: whoever may put that tag on an agent grants ungated local execution, so it is a high-stakes tag in the sense of ADR-0065 point 8.
