# ADR 0107: A one-off starts only from a recipe that carries the task's tags

**Status:** Accepted (2026-12-18)

**Builds on:** 0068 point 6 (the one-off recipe selection this changes), 0036 point 3 and 0037 (a task dispatched by its tags, to a running agent or a one-off), 0006 (temporary agents and their recipes), 0044 (the tag as the single capability primitive; a secret's tag grants the right to resolve a task's secret reference), 0049 (credential injection fills the secret per run), 0060 point 3 (owner's tags read afresh). **Amends:** 0068 point 6. **Supersedes:** nothing.

## Context

0068 point 6 widened what a one-off may start from. Before it, a task no running agent could take needed a recipe that already carried every one of the task's tags (0036 point 3). 0068 relaxed that: a one-off may start from any template that can start a temporary agent, the task's tags are added to the template's own, and the templates are ranked by how many of the task's tags each already carries, picking the first with budget headroom. The stated gain was that "a task no longer waits only because no recipe already carries its tags."

That relaxation treats a recipe as a tag carrier, but a recipe is more than that. A recipe is the one-off's whole profile: its backend, its account, its tools, and above all its working directory and instructions, which are what the one-off actually does. Adding a task's tags to a recipe gives the one-off the tags' capabilities, but it does not change the recipe's instructions to fit the task. A recipe built to do one job, run for a task it does not match, does that job and not the task's.

This is not hypothetical. A task meant for a PR-review one-off was dispatched, its intended review recipe had no account and so no budget headroom and was therefore skipped, and selection fell through to the next recipe with headroom, one built for an unrelated job. That recipe carried none of the task's tags, yet it was still a candidate under 0068 point 6 (its coverage was simply zero), so the one-off ran the wrong job under the wrong instructions. The maintainer's decision: a recipe that does not match the task is the wrong recipe, and pao must not pick it up.

Two further points share the shape. The selection already requires that a recipe reach a task's attached proxied tools, because a recipe that cannot reach them cannot do the task (0068 point 6, the attached-tool check in the one-off picker). A task's attached secret is the same: a secret resolves per run only through the tag that carries it (0044, 0037 point 3, 0049), so a recipe that does not carry that tag cannot deliver the secret, and running the task on it means running it without the credential it was given.

## Decision

1. **A recipe is a candidate for a task only if it carries every one of the task's tags.** This reverses the widening in 0068 point 6 and restores the rule 0036 point 3 drew: the recipe the one-off starts from must already carry each of the task's tags. A recipe that carries none of them, or only some, is not a candidate, even though adding the task's tags would give the one-off those capabilities, because the recipe's instructions and working directory, which define what the one-off does, do not change to fit the task. A recipe's tags are its author's declaration of which tasks it is fit to run.

2. **Among the candidates, the rest of 0068 point 6 stands: they are ranked, and the first with headroom wins.** Every candidate carries all of the task's tags, so "most of the task's tags covered" no longer separates them; they are ranked by the fewest tags the task does not ask for, then first by name. Headroom is not a filter applied before ranking: pao takes the first ranked candidate whose account has budget headroom, an unmetered account always qualifying. The one-off carries the recipe's tags. The owner must hold every tag the one-off will carry, checked at launch and read afresh at each dispatch (0060 point 3).

3. **A task that attaches a secret is served only by a recipe that carries at least one of the secret's tags.** A secret declares a list of tags, and any subject carrying one of them may resolve it per run (0044 point 2, 0037 point 3), the real value filled at the egress proxy (0049). A recipe that carries none of the secret's tags cannot deliver it to the one-off, so it is not a candidate for a task that attaches that secret, the same way a recipe that cannot reach an attached proxied tool is already excluded; this check runs at the same moments as that one, at selection and again at each dispatch (0060 point 3). A secret that declares no tags is open to every task, so it adds no requirement and excludes no recipe. Where one of a secret's tags is also one of the task's own tags, point 1 already requires it; this point binds a secret whose tags the task does not itself list.

4. **With no candidate that has headroom, the task waits.** When no recipe carries every one of the task's tags, or every such recipe lacks an owner-held tag, cannot reach an attached tool, cannot carry an attached secret's tag, or has no budget headroom, the task waits with the reason in its log, and the operator is told once, as 0068 point 6 already says for the no-usable-template case. It is never run on a recipe that does not match. The reason distinguishes three cases so the operator knows which fix to apply: no recipe carries the task's tags (add or retag a recipe); a matching recipe exists but has no budget headroom (free or add budget); and matching recipes exist but are all excluded because the owner lacks a carried tag, a recipe cannot reach an attached tool, or none carries any of the attached secret's tags (fix the grant, the tool reach, or the secret's tags).

## What this ADR deliberately does NOT decide

- Whether a recipe may later declare itself open to tasks carrying more than its own tags (an explicit opt-in to the widening this ADR removes), left until a real need for one appears.
- The exact wording of the waiting notice (0068 point 6 already leaves it open).
- Any change to how a one-off carries its tags, is bounded by its owner, or is torn down; those stay as 0068 and 0037 set them.

## Consequences

- A task is never run by a recipe built for a different job. The wrong-recipe pickup that motivated this ADR cannot recur: a recipe carrying none of the task's tags is no longer a candidate.
- A recipe's fitness for a task is explicit and author-owned: to serve a task, a recipe must declare the task's tags on itself. A reviewer recipe carries the review behaviour tag and its token tag; a task carrying those runs only on a recipe that carries them.
- A task that today falls through to a mismatched recipe will, under this ADR, wait instead. This is the intended change. The operator resolves it by giving a matching recipe budget headroom, or by adding a recipe that carries the task's tags. The 0068 gain, that a task need not wait for a pre-declaring recipe, is given up on purpose: matching the recipe's profile to the task is worth more than never waiting. The log reason names which of the three cases applies, so the operator sees what to fix without inspecting recipes by hand.
- The secret requirement mirrors the existing attached-tool reach check, closing the case where a secret-bearing task runs on a recipe that cannot deliver the secret.
- 0068 point 6 is amended; 0068 otherwise stands. 0036 point 3's original requirement, that a one-off's recipe already carry the task's tags, is in effect restored and stated here.
