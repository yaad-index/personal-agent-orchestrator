# ADR 0072: A task may be commented on, edited or released by those who may cancel it

**Status:** Proposed

**Builds on:** 0036 (tasks; the agent working a task reports on it; a task's file never holds a secret's value), 0071 (a task-admin agent sees the tasks the operator may see and may cancel them), 0060 (a task is no stronger than its owner, read afresh), 0061 (a task change reaches its owner, as a labelled notice), 0062 (standing authorization), 0068 (who may give a task its tags), 0004 (the gate). **Amends:** 0071 point 3, which allowed a task-admin agent only to cancel: it may now also comment on, edit and release a task in its view, as this ADR sets out; and 0062 point 1, which arms standing authorization on the task's owner being the operator: it now also needs the task's text to be the operator's, as point 6 sets out. **Supersedes:** nothing.

## Context

Today a task can only be created, read, reported on by its assignee, canceled by its owner, the operator or a task-admin agent (0071), and resumed by the operator. Once a task is written, nothing about it changes but its status and its log.

That leaves three gaps a person looking after their work runs into:

- An agent reports a task blocked and asks a question in its comment. The owner can read the question but has no way to answer on the task: the answer has to reach the agent's session some other way, outside the task, and the task's log does not record it.
- A task's description turns out wrong or incomplete. Today the only fix is to cancel it and create a new one, which loses its log and its links.
- A task is stuck with an agent that is not getting anywhere. Today it can only be canceled, not handed back to be dispatched afresh.

Each of these is an act on a task that is not over, done by someone who could already cancel it. Canceling is the strongest of them, since it ends the task, so the same people may do these lesser things. What a task may reach does not change: its tags, its attachments, whether it still asks, its owner and its parent stay as created, since 0060 and 0068 decide them at creation and an edit must not get around those checks.

## Decision

1. **Who may comment on, edit or release a task is who may cancel it.** Its owner, the operator for a task it can see, and an agent carrying a task-admin tag for a task in its view (0071 points 2 and 3). The task must not be over: not done, failed or canceled. Anyone else is refused, as for a cancel. The assignee still reports through 0036 point 4, not through these acts, unless it is also one of these.

2. **A comment is recorded in the task's log and delivered to its assignee.** The comment goes into the log under its author's name. If the task has an assignee, pao delivers it to the assignee's session as a labelled notice (0061 point 3) naming the task and the author, with the comment quoted. It is the way to answer a question an agent asked on a blocked task. pao does not change the task's status: the assignee reports running again itself when it goes on (0036 point 4). A task with no assignee keeps the comment in its log only: the agent given it next is briefed on the task's text, not its log, so what it must know belongs in an edit (point 3). The owner is told of a comment someone else made, as for any change (0061). A comment is at most the size of a log entry.

3. **An edit changes a task's text, and nothing else.** The fields an edit may change are the title, the description, the definition of done and the how. Its tags, attachments, still-ask setting, owner and parent are not edited. An edited task is checked as a new one's text is, and refused whole if any field fails. The log records each changed field with its earlier text, so nothing written is lost. If the task has an assignee, the assignee is told what changed, with the new text, as a labelled notice. The owner is told of an edit someone else made.

4. **A release takes a task back from its assignee to be dispatched afresh.** Only a task that has an assignee and is not paused is released. Its assignee is told to stop, as for a cancel, and the task goes back to open with no assignee, so dispatch hands it out again as if it were new. A one-off working it is removed as when a run ends, and the task is not dispatched again until that is done. The task keeps its log. pao does not keep the released agent from being picked again: which agent dispatch picks stays 0036 point 3's. The owner is told of a release someone else made.

5. **Every act goes through the gate.** An agent's comment, edit and release go to the gate as its other task acts do (0004), each under its own action name, and never under the task's standing authorization (0062), since they are not that task's work. The gate's request names the task's id, title and owner. For a comment it carries the comment, and for an edit the fields changed with their new text, so whoever answers sees what is being said or changed. The operator's acts are not asked but are held to the deny rules, as its other task acts are (0062 point 5).

6. **Text the operator did not write ends a task's standing authorization until the operator accepts it.** Standing authorization (0062) lets a one-off run a task's in-scope calls without the gate asking, on the strength of a task the operator owns and wrote. Once anyone other than the operator may change the task's text, ownership alone no longer says the operator wrote it. So a comment on a task or an edit to it by anyone other than the operator turns standing authorization off for the task, not only for the run then working it:
   - From then on every run of the task, the current one and any after it, sends its calls to the gate, as if the task still asked.
   - A release (point 4) does not turn it back on. The run dispatched after a release is gated as the run before it was.
   - It is on again only when nothing the operator has not accepted stands on the task: no text and no comment from anyone else. An edit by the operator saves the task's text as the operator's, which clears an earlier edit by someone else but not a comment, since a run can still read the comment in the task's log. A comment by someone else keeps standing authorization off until the operator accepts the task as it stands, comments included. Accepting also clears an edit by someone else. It applies again from the run's next call.
   - Turning it off, and turning it back on, are each recorded in the task's log.

   A comment by the operator neither turns it off nor turns it back on.

## What this ADR deliberately does NOT decide

- The action names, tool names, commands and the API shape of these acts, and of the operator accepting a task's text.
- Pinning a task to a named agent, or keeping a released task from the agent it was taken from.
- Editing a task's tags, attachments or still-ask setting, even while it has no assignee.
- Editing or commenting on a task that is over, or reopening one.
- A comment or edit on another node's task.
- How the UI shows these acts.

## Alternatives considered

- **Answer a blocked agent through its session, not the task.** It works today, but the answer is not in the task's log, the owner cannot see it was given, and a task-admin agent has no way to do it. A comment keeps the exchange with the task.
- **Allow editing tags and attachments while a task has no assignee, with the creation checks run again.** It would let a task be widened without being recreated. It was left out: an edit by a task-admin agent of another's task's tags would need its own rules on whose holding is checked, the editor's or the owner's, and the cases that need it can be met by canceling and creating anew.
- **End standing authorization only for the run that was working the task, and have a release check whether the text changed.** A release would turn it back on only if the text were as the operator last left it. It closes the same gap, but the state would live in two places, the run and the release, and any other way a task gets a new run would need the same check. Keeping it on the task covers every run.
- **Refuse comments and edits on a task under standing authorization, instead of ending it.** It is simpler but would leave an operator-owned unattended run with no way to be corrected except canceling. Ending standing authorization keeps the task going under the gate.

## Consequences

A person, or the agent they talk to about their work, can answer a blocked task, fix a task's text and hand a stuck task back without canceling it and starting over. The task's log keeps the whole exchange, including the text an edit replaced.

The cost is that a task's text is no longer fixed once written. An agent working a task may be told of a change mid-run, and has to work to the new text from then on. An edit or comment by a task-admin agent is text an agent wrote reaching another agent's session. It goes to the gate first, and it carries no authority beyond the task's own: it cannot widen what the task may reach, and on an operator's task it brings back the gate for every run of that task until the operator accepts the text (point 6). A gate policy that allows these acts without asking would let a task-admin agent steer every task in its view unasked; the operator decides that in the policy, not this ADR.
