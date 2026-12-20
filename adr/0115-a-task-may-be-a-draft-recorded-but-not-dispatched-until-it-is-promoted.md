# ADR 0115: A task may be a draft, recorded but not dispatched, until it is promoted

**Status:** Proposed (2026-12-20)

**Builds on:** 0036 (the task is the unit pao dispatches, by tags and budget; point 6 leaves the set of task lifecycle shapes open to grow without an ADR), 0107 (a task is dispatched to a recipe that carries its tags), 0113 (a task's priority; raising to an exempt value is operator-only), 0062 (a live task runs under its own standing authorization), 0072 (a task is edited, commented or released by those who may cancel it), 0073 (a task-admin agent may ask to make the operator's tasks), 0071 (a tag may give an agent the operator's view of tasks), 0061 (a task's status change reaches its owner), 0108 (the operator-only overspend floor). **Relates to:** the operator's draft-tasks concept (2026-12-20). **Amends:** 0036 (adds a draft state, excluded from the dispatch candidate set of point 3, as a first-class lifecycle shape; the dispatch-and-report model is otherwise unchanged).

## Context

pao has no place to record a task-idea the operator does not want to forget but is not ready to run. Today, creating a task means it enters dispatch at once: pao matches it by tags and budget (ADR-0036 point 3) to a recipe that carries its tags (ADR-0107), and an agent picks it up. There is no way to park the intent.

The operator wants a capture space inside pao: *"the one I want there but not picked up by anyone yet, that is a draft"*, and *"not exactly a to-do, but I need to log ideas there so I don't forget"*. So a draft is a recorded task that is **not dispatched**, held until the operator promotes it. ADR-0036 point 6 already leaves the set of task lifecycle shapes open; this ADR adds the draft state, made first-class because it changes dispatch eligibility and is an operator-facing control.

## Decision

1. **A task may be in a `draft` state: recorded and owned, but not a dispatch candidate.** pao's dispatcher never selects a draft: it is excluded from ADR-0036 point 3's tags-and-budget matching and from ADR-0107's recipe candidacy. A draft is a capture and parking space for an idea the operator does not want to forget, not a prioritised to-do list.

2. **A draft may be incomplete.** It need carry only a description; the rest of the task shape (the definition-of-done, the how/template, tags, attachments, ADR-0036 point 2) may be filled in at or before promotion. Because a draft is never dispatched, while it is a draft it needs no tags to match a recipe (ADR-0107) and no budget headroom (ADR-0036 point 3).

3. **Promotion turns a draft into a live task, gated at least as strongly as creating that task live.** On promotion the task enters the normal path as a task created live does: tags-and-budget dispatch (ADR-0036 point 3), recipe match (ADR-0107), priority (ADR-0113). Promotion is **not** a hard block and **not** operator-only, but it carries the **same gate level as creating the equivalent task**, so it is never a way around that gate: promoting an operator-owned draft into a live operator task is **red** (control-plane), the level `pao.create_operator_task` already carries (ADR-0073), so an agent that promotes it is asked at the gate and the operator answers, which is precisely how an agent promotes "when the operator asks it to". The owner's tags and authorization are checked **at promotion** (ADR-0060 point 3, read afresh), not when the draft was written, since a draft may be older or incomplete. A draft **promoted by anyone other than its owner starts with standing authorization off** until the owner accepts the task as it stands (ADR-0072 point 6), exactly as a non-owner edit or comment does, so a promotion cannot hand a task standing authorization its owner did not vet. The overspend floor still holds: raising to an exempt priority is operator-only (ADR-0113), so a promoted task is budget-gated. A draft that does not yet carry what dispatch requires (routing tags, a how) cannot be promoted and stays a draft with a stated reason.

4. **A draft runs nothing, so it carries no authorization and no gate exposure.** It holds no standing authorization (ADR-0062) and reaches no agent until promoted; nothing about a draft is decided at the per-action gate (ADR-0004), because nothing executes. The gate applies only once it is a live task and an agent acts on it.

5. **Draft management is part of pao's task tools, scoped per user exactly as all task management.** Creating, editing, promoting and deleting a draft are pao MCP task operations (ADR-0016), and who may do them is who may do them to a task (ADR-0071 and ADR-0072): an agent reaches only its own user's tasks, its own and those its user's grants reach, never past them (ADR-0012 point 2, ADR-0071), so **an agent never modifies another user's tasks or drafts**. This ADR adds no cross-user reach. Because a draft runs nothing, creating or editing one is harmless and gated like any task operation (ADR-0073 for a task-admin agent, ADR-0072 for who may cancel), and promotion follows the same chain (point 3), not a special operator-only rule.

6. **A draft is shown apart from the live queue.** The operator's task view (ADR-0071) lists drafts separately from dispatched and running tasks, so the dispatch board is not cluttered by parked ideas. Promotion is a status change and reaches the owner as any status change does (ADR-0061).

7. **This adds a first-class lifecycle state to ADR-0036.** Point 6 of ADR-0036 leaves lifecycle shapes open; `draft` is made explicit here, rather than left implicit, because it changes dispatch eligibility (point 1) and is an operator-facing control, not merely another task type.

## What this ADR deliberately does NOT decide

- The task file field or folder that holds a draft (ADR-0036 leaves the folders open; a `drafts` folder or a state field on the task file is the build's choice).
- The exact UI for drafts and for promoting one, beyond point 6 (shown apart; promotion is gated per point 3).
- Whether a draft may carry a schedule, or be promoted into a recurring task (open).
- The precise create-permission for a non-operator agent, beyond point 5 (creation is harmless; promotion is gated per point 3, at the level of creating the equivalent task).
- **Any change to plan mode (ADR-0094/0105).** A plan-mode agent emitting drafts is a separate concept the operator has flagged for a later discussion; it is not decided or touched here.

## Consequences

- The operator gets a capture space in pao for task-ideas he does not want to lose, without them running. Creating a task is no longer all-or-nothing (create means dispatch); intent can be parked.
- A draft carries no authorization and no gate exposure, so it is safe to accumulate and safe for an agent to add to: nothing runs until the task is promoted. Promotion carries the same gate level as creating the equivalent task (red for an operator task), so it is never a way around that gate, and because raising to an exempt priority stays operator-only (ADR-0113), promoting cannot turn drafts into budget-exempt running work.
- `draft` is a first-class state on ADR-0036's open lifecycle, excluded from dispatch, so the dispatcher and recipe selection (ADR-0107) skip it with no special case; promotion drops it into the normal dispatch path with no new dispatch rule.
- Keeping plan mode out holds this ADR to the capture-and-promote model; the plan-mode link is left for its own later discussion.
