# ADR 0094: An agent runs in a permission mode that sets the gate's default

**Status:** Proposed (2026-12-12)

**Builds on:** 0004, 0062, 0063, 0064, 0090, 0065, 0007, 0009, 0056. **Amends:** 0004 (the gate's uncovered-action fallthrough is no longer always an ask: an agent's mode chooses what becomes of an action nothing else decided). **Supersedes:** nothing.

## Context

An action an agent takes runs unasked only when something covers it: a rule allows it, its risk is in `auto_allow` (ADR-0004), a task's standing authorization scopes it (ADR-0062), a carried tag admits the command (ADR-0063, 0064), it only reads (ADR-0090), or it touches the agent's own files. Everything else escalates to a judge and then to the operator, and an unanswered question denies it (ADR-0004).

For an agent driven interactively from chat, with no task behind it, almost nothing covers an ordinary write or a shell command that is not a plain read. So the operator is asked a question for nearly every step, and answering each one in turn is slow, breaks the operator's flow, and in practice is worse than doing the work by hand. The confusion and the frequency are the same cause: the gate's default for an uncovered action is a question, and for a trusted interactive agent that default is wrong.

The operator wants, for an agent they trust and are present for, the ergonomics of an assistant that just acts, with the few things they never want done without a question still held back. The gate already has every fence this needs: a deny set, ask rules, the exec tag bound, the shell parser. What it lacks is a per-agent switch over its own default.

## Decision

1. **An agent carries a permission mode: `ask`, `auto` or `plan`.** It is the agent's, set by the operator who holds it (ADR-0012), carried by a profile or a tag so a bundle of trusted agents share one (ADR-0065), and read afresh on every call (ADR-0062). The default is `ask`, so an agent with no mode set behaves exactly as today.

2. **The mode decides only the gate's final fallthrough, never anything ahead of it.** The gate's precedence is unchanged (ADR-0004, 0063): a deny rule, an ask rule, a task's refused standing authorization, the exec tool's tag bound, and the shell parser's refusal all come first and all still bind, in `auto` no less than in `ask`. The mode replaces only what the gate does with an action nothing above decided, which today is an escalation to the judge and then a question to the operator.
   - **`ask`** (the default): unchanged. The uncovered action goes to the judge if there is one, then to the operator; an unanswered question denies it.
   - **`auto`**: the uncovered action is allowed, within the floor of point 4. The judge is not consulted and the operator is not asked.
   - **`plan`**: the uncovered action is refused, never asked. Only what runs unasked today (a read, ADR-0090; the agent's own files) runs; everything else is denied with its reason (ADR-0063 point 8), so the agent can be driven strictly read-only.

3. **`auto` covers the agent's own shell, not pao's exec.** In `auto`, a shell command (the Bash built-in, ADR-0064 point 1) that the parser resolves and no rule decides runs unasked: it runs in the agent's own environment as the agent's own user, whose blast radius the operator weighed when they chose `auto` for this agent. The exec tool (ADR-0064), which pao runs on a granted host as a login user with pao's own credential, is **not** widened by a mode: an exec command outside its carried tag's scope asks or denies as before, because it crosses a host boundary with a credential the agent never holds, and a mode is not a grant. A shell line the parser cannot resolve is still refused unasked by the parser (ADR-0063 point 4), in every mode.

4. **A floor holds under every mode.** The node keeps a not-to-auto floor of classes that still ask, or deny, even in `auto`: the operator's existing deny and ask rules (which already come first), plus a configurable set `auto` may not cross, defaulting to a fetch that leaves the node for its own or a private network (ADR-0090 point 4) and a command the parser placed in the recurse-or-deny class it could not fully resolve (ADR-0063 point 5). So `auto` is "allow what nothing denied and the floor permits", never "allow everything". The floor is node configuration, the operator's to widen or narrow; a narrower floor is the operator's informed choice for an agent they trust.

5. **The mode is visible and live.** An agent's current mode is shown with the agent (ADR-0007), so the operator always knows whether questions are coming. The operator sets or changes it from chat and the UI (ADR-0009, 0056), and a change takes effect on the next call, since the mode is read afresh (point 1). Changing a running agent's mode does not reach back over a question already pending.

## What this ADR deliberately does NOT decide

- The wire and config shape of the mode (a field on the agent, a profile key, a tag) and of the floor's configurable set; left to implementation.
- Whether `auto` should ever be time- or count-bounded (lapsing back to `ask` after a while, or after N actions); a later ADR if wanted.
- Per-channel or per-conversation modes (ADR-0058): the mode is the agent's here; a finer binding is a later ADR.
- Whether an operator may opt a class back into the judge within `auto`, beyond the floor of point 4.

## Consequences

A trusted interactive agent runs without a question for ordinary work, which is the ergonomics the operator asked for and the one change that removes both the frequency and the confusion of the gate at their shared root. Existing agents are unchanged, since the default stays `ask`. The operator's deny and ask rules, the exec tag bounds, and the shell parser keep binding under `auto`, so `auto` loosens the default and not the fences, and the one place an operator most wants a question (a host reached over ssh with pao's credential) is exactly the one a mode never touches. The cost is that `auto`, for the agent's own shell, gives a trusted agent the blast radius of its own user without a per-command question, which is the price of the ergonomics and why the mode is per-agent, opt-in, floored, and visible rather than a global switch. `plan` gives a read-only agent for a dry run. This builds on ADR-0004 (the gate whose default it makes an agent's choice), 0062 (read-afresh, standing authorization), 0063 and 0064 (the command fence a mode does not cross), 0090 (what already runs unasked), 0065 (the profile or tag that carries the mode), 0007, 0009 and 0056 (where the mode is shown and set); it supersedes nothing.
