# ADR 0062: A task runs under its own standing authorization; the gate is for what has none

**Status:** Proposed

Builds on ADR-0004 (the approval gate and its risk levels), ADR-0012 (grants and the access matrix), ADR-0044 (the tag as the capability primitive), ADR-0037 (the task and its dispatch), ADR-0041 (task-agents) and ADR-0060 (a task's tags checked at creation and again at every dispatch, read afresh). Supersedes nothing.

## Context

The approval gate (ADR-0004) asks the operator before a tool call at or above a risk level, and auto-allows below it. That is the right model for an operator at the keyboard: a risky call is held until they say yes.

It is the wrong model for a task that runs unattended. A task is dispatched to an agent carrying the task's tags, and its owner had to hold every one of those tags when the task was created, and again at dispatch (ADR-0060 point 3). The task was authorized once, up front. But the gate still asks per call, so a task fired on a schedule while no operator is watching stalls on an approval no one will give. Classifying tools by risk does not fix it: a task's calls carry fresh arguments each time, so nothing pre-approves them, and the unattended run still blocks.

The missing idea is that authorizing the task was the approval. This ADR makes a task's authorization standing, so the task runs within it without asking again, and narrows the per-call gate to what has no such authorization.

## Decision

1. **A task's tags are its standing authorization.** Creating a task with tags its owner holds authorizes the task to use the accesses those tags grant (ADR-0012, ADR-0044). The dispatched agent carries exactly those tags and can call only the tools they grant, so a call it makes within that scope is already authorized and does not go to the gate: the authorization was granted when the task was made and re-checked at dispatch (ADR-0060 point 3), not deferred to each call.

2. **The gate asks for a call that has no standing authorization.** The per-call gate (ADR-0004) remains for an operator acting interactively and ad-hoc, a call made outside any task's standing authorization; such a call is held for the operator as before. The deciding thing is the call's provenance, not its risk alone: a task-context call is covered by the task's authorization, an ad-hoc operator call is not.

3. **A standing deny overrides every authorization.** Some actions must never run, by anyone, however authorized. A configured hard-deny refuses such a call outright, from a task or an operator alike, and records the refusal; it is never a gate question and cannot be approved in the moment. This is the one thing an authorized task cannot do, and it is where a never-do rule on a specific target lives.

4. **The tag scope is the autonomy boundary, so least-privilege tagging is load-bearing.** Because an authorized task runs its in-scope calls unattended, its tags define exactly how much it can do on its own; a task tagged more broadly than its work needs is a broader standing authorization running without supervision. Tagging a task is therefore setting how much autonomy it has, and the create-time and dispatch-time checks (ADR-0060 point 3) are what keep that no larger than its owner's own access.

5. **Whether a subset still asks inside an authorized task is the one open choice.** The recommended default is the pure boundary: nothing within a task's tag scope asks, and the standing deny of point 3 is the only hard stop. For a task whose owner wants to watch it anyway, a per-task "still ask" flag opts that one task back into the gate and queues its calls for the operator, which is the owner's explicit choice on that task rather than a global rule that would reintroduce the stall for every unattended task. The decision to confirm is this: default to the pure boundary plus the optional per-task flag, or keep a global high-risk subset that always asks even inside a task.

## What this ADR deliberately does NOT decide

- The per-tool risk classification of a particular tool set (the interactive gate's auto-allow set); that is config, separate from this model.
- The exact mechanism by which a call carries whether it is made under a task's standing authorization.
- The full shape of the standing-deny rule (per-tool, per-target, per-argument), beyond that it is a hard refusal that overrides authorization.
