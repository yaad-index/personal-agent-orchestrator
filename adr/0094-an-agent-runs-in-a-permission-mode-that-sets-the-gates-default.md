# ADR 0094: An agent runs in a permission mode that sets the gate's default

**Status:** Proposed (2026-12-12)

**Amended-by:** ADR-0104 point 3 (auto's point-4 floor is replaced by a short deny-list that refuses; an unresolved line is no longer asked under `auto`)

**Builds on:** 0004, 0062, 0063, 0064, 0090, 0065, 0012, 0068, 0007, 0009, 0056. **Amends:** 0004 (the gate's uncovered-action fallthrough is no longer always an ask: an agent's mode chooses what becomes of an action nothing else decided). **Supersedes:** nothing.

## Context

An action an agent takes runs unasked only when something covers it: a rule allows it, its risk is in `auto_allow` (ADR-0004), a task's standing authorization scopes it (ADR-0062), a carried tag admits the command (ADR-0063, 0064), it only reads (ADR-0090), or it touches the agent's own files. Everything else escalates to a judge and then to the operator, and an unanswered question denies it (ADR-0004).

For an agent driven interactively from chat, with no task behind it, almost nothing covers an ordinary write or a shell command that is not a plain read. So the operator is asked a question for nearly every step, and answering each one in turn is slow, breaks the operator's flow, and in practice is worse than doing the work by hand. The confusion and the frequency are the same cause: the gate's default for an uncovered action is a question, and for a trusted interactive agent that default is wrong.

The operator wants, for an agent they trust and are present for, the ergonomics of an assistant that just acts, with the few things they never want done without a question still held back. The gate already has every fence this needs: a deny set, ask rules, the exec tag bound, the shell parser. What it lacks is a per-agent switch over its own default.

## Decision

1. **An agent carries a permission mode: `ask`, `auto` or `plan`.** It is the agent's, set by the operator who holds it (ADR-0012), carried by a profile or a tag so a bundle of trusted agents share one (ADR-0065), and read afresh on every call (ADR-0062). The default is `ask`, so an agent with no mode set behaves exactly as today.

2. **`auto` decides only the gate's final fallthrough; `plan` is the one exception.** The gate's precedence is unchanged (ADR-0004, 0063): a deny rule and an ask rule come first and bind under every mode, and for `auto` so do a task's refused standing authorization, the exec tool's tag bound, and the shell parser. `auto` replaces only what the gate does with an action nothing above decided, which today is an escalation to the judge and then a question to the operator. `plan` goes further, overriding the allows that come before the fallthrough too, as its bullet says, because a read-only agent is its whole purpose.
   - **`ask`** (the default): unchanged. The uncovered action goes to the judge if there is one, then to the operator; an unanswered question denies it.
   - **`auto`**: the uncovered action is allowed, within the reach of point 3 and the floor of point 4. The judge is not consulted and the operator is not asked. An `auto` allow is recorded as its own decision (its own `Via`), **never as the operator's answer**: it does not satisfy any check that an action was answered by the operator, so it can never stand in for the operator's authorization of a task or a trigger (the `OperatorAnswered` / `Via == "operator"` check keeps its meaning).
   - **`plan`**: a strictly read-only agent, and the one mode that reaches past the fallthrough. A read (ADR-0090) runs; every other local action (point 3) is refused with its reason (ADR-0063 point 8), overriding the allows that would otherwise run it ahead of the fallthrough too: the agent's own files, an allow rule, a remembered "always", and a covered standing authorization. Only a deny rule and an ask rule still bind ahead of it, so an ask-ruled action still asks rather than being refused. A non-local action (point 3) keeps its normal gating; `plan` refuses, it does not grant.

3. **A mode reaches only the agent's own local actions.** `auto` and `plan` govern what the agent does in its own environment: its own tool calls and its own shell (the Bash built-in, ADR-0064 point 1). A mode is not a grant and not operator authority, so it does **not** reach, and leaves gated exactly as today whatever the mode:
   - the **exec tool** (ADR-0064), which pao runs on a granted host as a login user with pao's own credential: an exec command outside its tag's scope asks or denies as before, attended or unattended, and the mode is placed so that it never decides an exec call (including an in-scope-but-attended exec, which escalates today);
   - a tool pao calls with **pao's own credential** rather than the agent's;
   - pao's own **control-plane operations** (spawning an agent, creating an operator task, firing a trigger, and the like).

4. **A floor still asks, or denies, even under `auto`.** Beyond the deny and ask rules that already come first (point 2), `auto` may not cross a floor of crossings a present operator most wants to see, defaulting to:
   - a **write to pao's own places** (the state directory holding the policy and the agent tokens, the config file, and the agents and profiles directories, the set pao already fences for owned-files): a file tool naming a path there, and pao's own file tools, and a non-read shell command a resolved path or redirect target of which lies there, stay asked even under `auto`. So an agent can never use `auto` to edit the deny rules, hand itself a wider mode, or rewrite another agent, which would turn `auto` into a tool for dissolving its own fences. This rests on the shell line having been resolved; an unresolved line is already floored by the bullet below, never auto-allowed, so the check is not a leaky path match but runs where the paths are known;
   - a shell command that **crosses a host** (`ssh`, a further hop) or **escalates privilege** (`sudo`, or any member of the recurse-or-deny class, ADR-0063 point 5) — the same boundary that keeps the exec tool out of a mode (point 3); under `auto` it runs with the agent's own keys and rights, so it stays asked;
   - a **shell line the parser could not fully resolve**, which stays asked as the gate does today (an unanswered question denying it, ADR-0063 point 4 as implemented), never auto-allowed;
   - a **fetch that leaves the node for its own or a private network** (ADR-0090 point 4).
   The floor is node configuration beyond these defaults, the operator's to widen. A command the operator wants denied or asked under every mode is their deny or ask rule, which binds first; the floor is the set `auto` additionally may not wave through.

5. **Conferring `auto` is the operator's; the most restrictive wins.** When a profile or tag carries a mode (point 1), a tag that carries **`auto`** may be conferred only by an operator who may set an agent's mode (ADR-0012, 0068), because `auto` is the only mode that loosens. A tag carrying `plan` or `ask` may be conferred freely, since it can only tighten or match. When an agent's profile and tags name different modes, the **most restrictive wins** (`plan` over `ask` over `auto`), so a bundle never widens an agent past the narrowest mode it was given, and a tag added at spawn can only tighten, never loosen.

6. **The mode is visible and live.** An agent's current mode is shown with the agent (ADR-0007), so the operator always knows whether questions are coming. The operator sets or changes it through the agent's or a tag's `mode:`, from the UI and the CLI (ADR-0056), and a change takes effect on the next call, since the mode is read afresh (point 1); a chat command to manage it may follow as tag management does (ADR-0009). Changing a running agent's mode does not reach back over a question already pending.

## What this ADR deliberately does NOT decide

- The wire and config shape of the mode (a field on the agent, a profile key, a tag) and of the floor's configurable set; the exact `Via` value an `auto` allow carries; and where in the gate's flow the mode hook sits so that it catches only point 3's local actions. Left to implementation, bounded by points 2 to 4.
- Whether `auto` should ever be time- or count-bounded (lapsing back to `ask` after a while, or after N actions); a later ADR if wanted.
- Per-channel or per-conversation modes (ADR-0058): the mode is the agent's here; a finer binding is a later ADR.
- Whether an operator may opt a class back into the judge within `auto`, beyond the floor of point 4.
- Provisioning a separate OS user per agent (the hard fence behind point 4's pao-places floor); a deployment and infra follow-up, not this ADR.

## Consequences

A trusted interactive agent runs without a question for ordinary work in its own environment, which is the ergonomics the operator asked for and the one change that removes both the frequency and the confusion of the gate at their shared root. Existing agents are unchanged, since the default stays `ask`.

The mode loosens the default and not the fences. The operator's deny and ask rules, a task's standing authorization, the exec tag bound, and the shell parser keep binding under `auto`. The crossings a present operator most wants to see stay asked even under `auto`: a host reached over ssh, a privilege escalation, a line the parser could not resolve, a fetch into the node's own network. A mode never reaches pao's own credential, pao's control-plane operations, or the exec tool, so `auto` cannot spawn agents, create operator tasks, fire triggers, or run a command on another host unasked, and an `auto` allow never counts as the operator having answered.

The cost is that `auto`, for the agent's own non-crossing shell and tools, gives a trusted agent the blast radius of its own user without a per-command question, which is the price of the ergonomics and why the mode is per-agent, opt-in, floored, conferred under the capability rules, most-restrictive-wins, and visible rather than a global switch.

An agent today runs as the **same OS user as the pao daemon**, so that blast radius would otherwise include pao's own state, and `auto` could edit the deny rules or widen its own mode. The pao-places floor (point 4) closes the tool path to that exactly and the shell path as tightly as the parser resolves, which with the unresolved-line floor is tight for ordinary lines; but the only **hard** fence between an `auto` agent's shell and pao's state is running the agent as a different OS user than the daemon. So `auto` is sound as shipped against ordinary mistakes, and a separate OS user per `auto` agent is the hardening that makes it sound against a determined or injected one. The deployment should move `auto` agents onto their own OS user, and until it does, `auto` on an agent that shares pao's user carries that residual. `plan` gives a strictly read-only agent for a dry run. This builds on ADR-0004 (the gate whose default it makes an agent's choice), 0062 (read-afresh, standing authorization), 0063 and 0064 (the command and exec fences a mode does not cross), 0090 (what already runs unasked), 0065, 0012 and 0068 (the profile or tag that carries the mode and the rules that confer it), 0007, 0009 and 0056 (where the mode is shown and set); it supersedes nothing.
