# ADR 0082: A node starts with its owner as operator and manages its channels

**Status:** Proposed (2026-12-08)

**Builds on:** 0078, 0022, 0055, 0081. **Amends:** 0022 point 2 (the node's owner is created flagged operator at the node's first start); 0055 points 1 and 5 (the managed file is on unless turned off, not off unless named); 0081 point 3 (an operator with no channel pao can show a message in is reached on the channels no one owns). **Supersedes:** nothing.

## Context

Setting up a node took steps that only make sense once it already runs:
- The node's `owner:` (ADR-0078) named the person the operator's agents belong to, but pao never created that person. Until someone added them and flagged them operator, the owner's agents belonged to a name the node didn't know, and nothing the owner sent was acted on.
- The management UI could add a channel only once `pao.yaml` named a managed file (ADR-0055). Without the line, the UI's channel pages showed what `pao.yaml` held and nothing could be added there.

## Decision

1. **The node's owner is its first operator.** When the node starts and `owner:` names no person yet, pao adds that person flagged operator, in one step, and logs it. A person of that name who already exists is left as they are, flagged or not: after the first start, the flag is the operator's to change (ADR-0022 point 2). The owner set in `pao.yaml` is the operator's own act, so this widens nothing ADR-0022 point 6 forbids.

2. **The managed file is on unless turned off.** Without `managed:`, it is `managed.yaml` beside `pao.yaml`. `managed: none` turns it off, and the UI then changes none of those settings, as ADR-0055 point 5 says. The file is still written only when the UI saves something, and still holds only the settings ADR-0055 lets it hold.

3. **An operator pao reaches on no channel of theirs is told on the channels no one owns.** The owner made operator by point 1 has no channel until one is added. pao's questions and notices about their agents go to the channels no one owns, such as the local channel, which the UI shows. Once they have a channel of their own, ADR-0081 applies unchanged, and those messages go there alone. A person who is not an operator and has no channel is still not reached; the operators' copy of a question about their agent goes on as before.

## Consequences

- A new node needs no step outside `pao.yaml` before its owner can use it: the owner exists, is the operator, and can add channels from the UI.
- A node whose `owner:` already names a person sees no change from point 1.
- A node without `managed:` in `pao.yaml` gets `managed.yaml` beside it the first time the UI saves a channel. pao needs to be able to write that directory then. Such a node that wants no file written sets `managed: none`.
- A node where `pao.yaml` is itself named `managed.yaml` can't use the default and must name another file or set `managed: none`; loading says so.
- If the owner's name is a tag an agent carries for another reason, the start that adds them fails with the owner-tag check's error (ADR-0065 point 6), as it would for a person added by hand.
