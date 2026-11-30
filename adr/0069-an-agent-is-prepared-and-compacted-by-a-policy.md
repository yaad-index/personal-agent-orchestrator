# ADR 0069: An agent is prepared and compacted by a policy, through its template's backend how-to

**Status:** Accepted (2026-11-30)

**Builds on:** 0007 points 3, 4 and 6 (a context watch runs a compaction flow at a threshold; health is read from the backend's own source; the control plane drives its periodic checks), 0065 (templates and instances), 0067 points 2, 3, 4 and 6 (a backend's menus, the operator's menu question, the quiet reading of a running agent, the re-check before sending), 0004 (the gate's questions), 0061 point 3 (an automated notice carries a label), 0002 (the terminal driver and the transcript pao follows). **Amends:** nothing. **Supersedes:** nothing.

## Context

0007 point 3 decided that pao tracks each agent's context usage and, at a configured threshold, runs a compaction flow, rather than letting an agent run out of context unnoticed. That point was never made concrete, and nothing implements it. Today an agent's context fills until its backend compacts it on its own terms, at the moment the window is full. By then the agent may be mid-work. Nothing has asked it to write down what it will need afterwards, so what it held only in context is summarized away.

What a compaction needs falls into two groups, and they belong to different records (0065):

- **How a backend is compacted, and how its context is read.** This is per backend. Claude Code compacts on a typed command and records, on each assistant turn in its transcript, the tokens of the context that turn was given. Another backend differs in both.
- **When a given agent should be compacted, and what it should do first.** This is per agent. A long-lived agent that keeps notes needs it most. A one-off for a short task rarely does.

A reader for Claude Code's context usage already exists outside pao and works. It sums the last assistant turn's input, cache-creation and cache-read tokens and divides by the context window. It is reliable only when given the right window: the window depends on the model and the account's tier, and a wrong one misreads the usage several times over.

## Decision

1. **A template says how its backend is compacted and how its context is read.** A template may carry:
   - **a context reader**, which names how pao reads this backend's context usage from the backend's own source (0007 point 4);
   - **the context window**, the size in tokens that usage is a share of, stated in the template because it follows the model and tier the template runs and cannot be read reliably from the backend;
   - **a compact command**, what pao sends into the agent's session to make the backend compact.

   The first reader is Claude Code's. It reads the transcript pao already follows (0002) and takes the most recent assistant turn's input, cache-creation and cache-read tokens as the context in use. A backend with no reader, or no compact command, cannot be compacted by pao.

2. **An agent's compact policy is its own and optional.** An instance may carry a compact policy:
   - **an ok-to-compact threshold** and **a must-compact limit**, each a percentage of the context window used, with the first below the second. Between them is the zone where compacting is welcome. At or past the limit, compacting is due;
   - **an optional prep prompt**, which pao sends the agent before compacting so it writes out what it will need afterwards.

   A recipe may carry a policy for the agents spawned from it, as it carries their other instance settings (0065 point 7). An agent with no policy is never compacted by pao, and its backend behaves as it does today. A policy on an agent whose template cannot be compacted (point 1) is refused when it is loaded or saved, not when it would first apply.

3. **pao watches each agent with a policy, and starts a compaction at one of two moments.** The control plane reads the agent's context usage as it already follows the agent (0007 point 6), at each assistant turn, so a reading is never older than the agent's last turn. It starts a compaction:
   - **when the agent is idle and its usage is in the ok zone.** An idle compaction never interrupts work. Idle takes all of these, each checked on its own:
     - its last turn has ended, and nothing has reached it or come from it for a quiet interval. This is the quiet reading 0067 point 4 starts from, and on its own it is not enough: an agent stopped at an unanswered menu, or waiting on a gate question, is quiet by construction;
     - no gate question about the agent is pending (0004);
     - no menu question about the agent is pending (0067 points 3 and 4);
     - its pane does not match its template's `blocking` (0067 point 2).
   - **when its usage reaches the must-compact limit, whether or not it is idle.** Here a compaction is due before the backend's own, so the limit should sit below the point where the backend compacts on its own. It still waits while a gate or menu question about the agent is pending, or its pane matches `blocking`, since what pao sends would land on that prompt instead of in the session.

4. **A compaction is a fixed sequence, one at a time per agent.**
   - **Prepare:** when the policy has a prep prompt, pao sends it to the agent as an automated notice carrying the notice label (0061 point 3), the same path a cancel or a task notice takes into a running session. pao then waits until the agent's turn in answer has ended, bounded by a timeout. At the must-limit, the timeout passing does not stop the compaction, since one is due regardless. In the ok zone, the agent becoming busy with other work stops the compaction, to be tried again the next time the agent is idle in the zone.
   - **Compact:** pao sends the template's compact command. Until the backend's compaction is seen to be done, pao holds other deliveries to the agent, so nothing is typed into a session that is compacting. The compaction is done when the reader reports usage below the ok threshold, or when the backend records its own compaction where the reader can see it.
   - **After:** if the compaction is not seen within a timeout, pao lets deliveries go again, tells the operator once, and does not try that agent again until its usage has moved, so a backend that does not compact is not sent the command over and over.

   Immediately before it sends the prep prompt, and again before the compact command, pao re-checks that no gate or menu question about the agent is pending and that its pane does not match `blocking`, as 0067 point 6 re-checks a pane before sending keys. If either check fails, it sends nothing: an ok-zone compaction stops, to be tried at the next idle moment, and a must-limit one waits.

   The compact command and the prep prompt come only from configuration, the template's and the instance's. Nothing an agent writes, and nothing on its screen, chooses what pao sends.

5. **Compaction is the operator's setting, and every compaction is recorded.** Only configuration sets a policy, through the files and the operator's surface. No agent sets or changes its own. Each compaction is a line in the agent's log: when it started, which moment started it, whether a prep turn ran, and the usage before and after. An agent's owner learns of it as it learns of the agent's other activity, not by a separate notice. The operator is told only when a compaction did not complete (point 4).

## What this ADR deliberately does NOT decide

- The configuration keys and their exact shape on the template, the instance and the recipe.
- Defaults: the quiet interval that makes an agent idle, the prep and compaction timeouts, and whether a template may suggest a default policy for its instances.
- The wording of a prep prompt pao might offer as an example. A policy without one compacts without preparing.
- Readers for backends other than Claude Code, and whether a reader may run as an external command.
- Whether the UI shows each agent's context usage, and how.
- How compaction interacts with a task an agent is working (0036): whether an ok-zone compaction waits for the task to end, or is welcome between its turns. This ADR leaves both possible: an idle agent with a task may be compacted, and its prep prompt is where it records the task's state.

## Consequences

- 0007 point 3 gets a concrete form: a backend how-to on the template, a policy on the agent, and two moments that start a compaction.
- A long-lived agent is asked to write down what it needs before its context is summarized, and is compacted when it is idle, rather than mid-work at the edge of its window.
- An agent without a policy is unchanged, so this is opt-in per agent and safe to add to a running node.
- The context window is configured, not inferred, so a wrong window is a configuration error to fix in one template, not a silent misreading across agents.
- pao sends a compaction command into an agent's session. The command is operator configuration and is held to the same rules as any text pao delivers: never chosen from the pane or the agent's output.
- A must-limit set at or above the point where the backend compacts on its own never fires. That is a configuration choice, and pao does not try to detect it.
