# ADR 0062: A task runs under its own standing authorization; the gate is for what has none

**Status:** Accepted (2026-11-28)

Builds on ADR-0004 (the approval gate, its risk levels and deny rules), ADR-0012 (grants and the access matrix), ADR-0044 (the tag as the capability primitive), ADR-0036 (the task, its declared tools and scripts), ADR-0037 (task dispatch), ADR-0041 (task-agents) and ADR-0060 (a task's tags checked at creation and again at every dispatch, read afresh). Amends ADR-0036 point 2. Supersedes nothing.

## Context

The approval gate (ADR-0004) asks the operator before a tool call at or above a risk level, and auto-allows below it. That is the right model for an operator at the keyboard: a risky call is held until they say yes.

It is the wrong model for a task that runs unattended. A task is dispatched to an agent carrying the task's tags, and its owner had to hold every one of those tags when the task was created, and again at dispatch (ADR-0060 point 3): the task was authorized once, up front. But the gate still asks per call, and an unanswered question is a denial, fail closed, so a task fired on a schedule while no operator is watching does not wait, it fails on its first gated call. Classifying tools by risk does not fix it, and not because a call cannot be pre-approved: a policy rule with a risk and no argument match pre-approves every call to a tool. It is that auto-allow is one global set, so pre-approving a tool frees it everywhere, in an agent's conversation and an agent-owned task alike, not only in the task the operator authorized. The scope that is missing is per task.

The missing idea is that authorizing the task was the approval. This ADR makes a task's authorization standing, so the task runs within it without asking again, and narrows the per-call gate to a call that has no such authorization.

## Decision

1. **Standing authorization is an operator-owned task's alone.** A task authorizes unattended execution only when its owner is the operator (an operator-owned trigger counts). Holding a tag has always meant "may reach it, subject to the gate", not "may act unattended", so an agent that owns a task gains no ungated calls from it: an agent-owned task keeps the per-call gate. An explicit unattended grant for agent owners is a later extension, not decided here.

2. **It is carried by a one-off agent run for the task, and its scope is the task's own tags, read afresh per call.** Standing authorization applies only to a one-off agent started for the task, whose session exists for it alone; a task picked up by a shared standing agent keeps the gate, because its calls cannot be told from the agent's other work. The scope is the pao-proxied tools the task's tags grant, read afresh on each call, never whatever the agent or its recipe happens to carry, since a recipe may carry more than the task's tags.

3. **Its scope includes the built-in tools the task declares, and this amends ADR-0036 point 2.** Built-in tools (Bash, Write, Edit, WebFetch) are granted by no tag, so a task's declared tools and scripts (ADR-0036) are what authorizes them under standing authorization: a declared built-in is authorized, an undeclared one is out of scope and still gates. This amends ADR-0036 point 2, which held that an attached tool is still bound by the gate. A declared script needs Bash to run, so declaring a script grants Bash; and declaring Bash is a whole shell the tag boundary does not bound, so declaring it in an unattended task is granting unbounded shell, which the operator must mean.

4. **A call under standing authorization is still checked, only not by a human.** The owner's grants are re-read afresh on each call, as ADR-0060 reads them at dispatch, and a call needing a tag the owner no longer holds is refused and the task is paused and surfaced (ADR-0060 point 4). Removing the human prompt does not remove the check: a tag revoked mid-run stops a running task, which the per-call gate used to backstop and standing authorization now must.

5. **A deny rule is checked first and overrides everything, the operator included.** The standing deny is the existing policy rule, a tool and a regex over the canonical input with effect deny (ADR-0004); because it matches the argument and not just the tool, it can stop one target of a broad tool (a lock or an alarm reached through a generic turn-off) while leaving the rest, which per-tool denial cannot. It refuses outright and is never a question. Today the operator's own calls bypass the whole policy-and-gate pipeline (approve() returns nil for the operator), so making a deny hold for anyone is an explicit change this ADR names: a deny is evaluated even for the operator, who skips only the ask, never the deny. The order is: deny rules, then standing authorization, then the gate.

6. **The gate remains for a call made outside any task.** An agent answering in a conversation and calling a tool with no task behind it still goes to the gate as today, and the per-tool risk config still serves that case. A one-off running a task can still receive messages, but a steered call is bounded by the task's scope all the same, so steering a one-off cannot widen what its task may do.

7. **The scope is the autonomy boundary, so least-privilege is load-bearing.** Because an authorized task runs its in-scope calls unattended, its tags and its declared built-ins set exactly how much it can do on its own, and a task scoped wider than its work needs is wider unsupervised power, declared Bash most of all. The create-time and dispatch-time checks (ADR-0060 point 3) keep that no larger than the operator's own access.

8. **Standing authorization is off until the operator opts a tag in.** The operator keeps a list of the tags that may run unattended, off by default, and a task runs under standing authorization only when every tag it carries is on that list; a task with any tag not on it keeps the gate. The opt-in is an enforced check at the point of authorizing a call, not a process note: creating the first operator-owned one-off tagged with a tag does not flip that tag's tools to never-asks unless the tag was opted in first. Opting a tag in is where the operator reviews what its tools can do and configures the denies for the dangerous ones, argument-level where a tool reaches across targets (a generic turn-off hitting a lock or alarm) or narrowing the entities exposed upstream. So the flip from always-asks to never-asks is a recorded decision, never a side effect of creating a task.

9. **Inside an authorized task, nothing in-scope asks; the per-task flag is the only added strictness.** The maintainer chose (2026-11-28) the pure boundary: within a task's scope nothing asks, the deny rule of point 5 is the only hard stop, and an optional per-task "still ask" flag can make one task stricter, never looser. The rejected alternative, a global high-risk subset that always asks even inside a task, would have brought the fail-closed failure back to every unattended task.

## What this ADR deliberately does NOT decide

- The per-tool risk classification of a particular tool set (the interactive gate's auto-allow set); that is config, separate from this model.
- The explicit unattended-grant for an agent-owned task (point 1), left for later.
- The exact mechanism by which a call is marked as made under a task's standing authorization, beyond that the scope checked is the task's tags and declared tools, read afresh, not the running agent's.
