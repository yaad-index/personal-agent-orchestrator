# ADR 0113: A task carries a priority, and config sets which priorities the budget gate blocks

**Status:** Proposed (2026-12-19)

**Builds on:** 0036 (a task is dispatched by its tags under the budget gate, point 3; FIFO within an account), 0035 (the budget figure, a metered account's readable / exhausted / fault states), 0108 (the operator override of a fault), 0014 (per-account budget), 0060 (a trigger creates a task), 0068 (tags bound what an owner may set), 0004 (the per-call gate). **Relates to:** #481. **Amends:** 0036 point 3 (the budget gate and the dispatch order now depend on the task's priority).

## Context

Today a budget-gated task waits whenever its account lacks headroom, and a budget fault (an unreadable figure, 0035 point 3) blocks every budget-gated dispatch equally. There is no way to say "this task runs regardless of budget" for work that must not wait, and no way to order waiting work. The operator wants a task priority that decides what the budget gate blocks, with the set of priorities left open rather than a fixed enum, so future behaviour can key off operator-defined values without a code change.

## Decision

1. **A task carries a priority, one value from a set the operator defines in config.** The values are arbitrary labels, not a built-in enum, so nothing downstream hard-codes a particular name; gate behaviour and ordering operate on whatever the config declares. The shipped default set is three, `high`, `normal`, `low`.

2. **Each priority value declares its budget-gate behaviour in config:** budget-*gated* (a task of that priority waits when its account lacks headroom, as today) or budget-*exempt* (dispatched regardless of the budget). The shipped default is `high` exempt, `normal` and `low` gated. Which values are exempt is therefore config, defaulting to this.

3. **A budget-exempt task is dispatched even when its account's budget is at fault or readably exhausted** (exemption bypasses both). This is the general, configurable form of the narrower need "a ready task must not be blocked by a spurious budget fault": 0108's override papered over the fault case, and priority covers both that and the genuinely-exhausted case, by the operator's declared choice. A budget-exempt task still spends real budget; the operator accepts that by marking its priority exempt.

4. **Setting or raising a task to a budget-exempt priority is operator-only.** A budget-exempt priority is permission to spend past the budget gate, the capability 0108 point 3 kept operator-held, so only the operator (or a trigger the operator authored, 0060) may set or raise a task to an exempt value. A non-operator owner or an agent, which can create tasks, may set and change priority only among the budget-gated values, never to an exempt one, so a prompt-injected agent cannot file `high` work and spend past the budget. A finer grant (an exempt-setting tag) may be added later; the floor is operator-only for now.

5. **Priority is changeable on the fly**, on a task whether it is waiting or already dispatched, taking effect at the next dispatch decision; a running task is not interrupted by the change. Every change is an authorized operation under the ownership rules (0068, 0004), and a raise to an exempt value is bound by point 4.

6. **A new task's priority is the configured default** (shipped default `normal`, a gated value). A task created by a trigger (0060) or by an agent takes that default unless its definition sets a gated priority; an exempt priority on such a task requires the trigger to be operator-authored (point 4), never an agent's own choice.

7. **Among waiting tasks, a higher-priority task is preferred for assignment**, the set being ordered in config, so priority orders the queue as well as gating it. Within one priority the existing order holds (0036's FIFO within an account).

8. **A dispatch that proceeds only because the task's priority is budget-exempt is logged**, in the task's log and the node log, as 0108 point 6 logs an override, so an exempt spend is never silent.

## What this ADR deliberately does NOT decide

- The exact config shape for declaring the values, their order, and each one's gate behaviour (the build's choice, within points 1, 2 and 7).
- How a budget-exempt priority interacts with any task-level spend limit or future per-priority budget (there is none today).
- The surface for an on-the-fly change beyond that it is an authorized operation (a command and the UI), and any finer "who may raise to which value" policy beyond the owner-or-operator bound of point 4.
- Whether priority affects anything beyond dispatch gating and ordering (compaction, scheduling): left until needed.

## Consequences

- Work that must not wait (a `high` task by default) runs regardless of budget state, so a spurious fault or a spent window no longer blocks it, at the cost of the spend the operator chose by marking that priority exempt.
- The default (`normal`, gated) keeps today's behaviour for ordinary work; nothing becomes exempt unless configured so.
- The arbitrary, config-defined value set lets later behaviour (scheduling, ordering, auto-assignment) key off operator-defined priorities without a code change per value, which is the point of the knob.
- The operator-only floor on exempt priorities (point 4) keeps the spend-past-budget capability operator-held, so an agent that creates tasks cannot escalate its own work past the gate, the bypass 0108 point 3 guarded.
- An exempt task on a readably-exhausted subscription window still meets the provider's own limit: the provider refuses the calls, so exemption lets the task start and spend whatever remains or hit the wall, it does not create budget. On a fault, where the figure is merely unreadable, the exempt task runs normally.
- Amends 0036 point 3: the budget gate is now "gated unless the task's priority is exempt", and dispatch order is priority-then-FIFO within an account; 0108's operator override still stands for a fault on gated work.
