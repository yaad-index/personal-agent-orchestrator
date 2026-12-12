# ADR 0096: A launch may seed from any harvest the launcher may read

**Status:** Proposed (2026-12-12)

**Builds on:** 0089, 0006, 0084, 0095, 0065, 0012. **Amends:** 0089 point 5 (a harvest not of the recipe's lineage is no longer refused as a seed), point 2 (a launch may seed from any harvest the launcher may read, not only one of its recipe's lineage), and point 4 (its seed note is extended by point 3 below to name a harvest of another recipe, or of none). **Supersedes:** nothing.

## Context

ADR-0089 lets a launch seed from a harvest of its recipe's lineage, and refuses a harvest of any other recipe (point 5). So work collected in a harvest can only ever feed another run of the same recipe. The operator wants to start an agent from any harvest, including one a restart left with no recipe (ADR-0084) and one from a different recipe, through the same launch dialog the agent page already uses.

A harvest's files are just files. What refuses them across recipes is a rule about lineage, not about capability: ADR-0089 point 3 already makes the harvest only the working directory, while the recipe still decides the profile, the tags and the account. So the lineage match bounds which files may feed which recipe, and never bounds what the launched agent may do.

## Decision

1. **Any harvest the launcher may read may seed any recipe's launch.** ADR-0089 point 5's refusal of a harvest "not of the recipe's lineage" is lifted: the seed need not belong to the launched recipe's lineage. The recipe still decides the profile, tags and account (ADR-0089 point 3), so **no pao capability rides in from the harvest**, whatever recipe or agent it came from. Its **files** can, though: a harvest may hold a secret a run left in its working directory (a `.env`, a token in `.git/config`, a transcript), and across recipes those files land with an agent whose tools and egress may reach further than the agent that wrote them. That file-borne exposure, not any pao capability, is the new risk, and it is why point 4 keeps cross-lineage seeding operator-only.

2. **What ADR-0089 keeps, it still keeps.** The seed must be a **complete** harvest (point 5); the recipe's template must name an instructions file or the launch is refused, since the agent is told what it continues (point 4); a seed is **not carried to another node** (point 5); and the harvest is **copied, never moved**, through a root opened on the new directory (point 3, ADR-0095). Only the lineage-match requirement is lifted.

3. **The instructions block names the harvest's origin.** ADR-0089 point 4's `pao:seed` block names the harvest, the agent it came from and when; when the harvest is of another recipe, or of none (ADR-0084), the block names that too, so the agent is never misled about where its directory came from. A curated harvest still says it was changed after its run (ADR-0095 point 4).

4. **Cross-lineage seeding is the operator's, for now.** An agent's own seeded launch stays bound to its recipe's lineage, as ADR-0089 point 5 has it: seeding from another recipe's harvest, or a recipe-less one, is a wider reach and is the operator's alone here. A later ADR may extend it to agents under a rule.

5. **The launch is the agent page's launch, with the seed preset.** "Launch from this" on a harvest opens the **same launch dialog as the agent page** with the harvest preset as the seed; the operator picks the recipe, the name and the channel, and the rest of the dialog is unchanged. There is no bespoke flow, and a recipe-less harvest needs no special case, because the dialog's recipe choice supplies the recipe the harvest lacks.

## What this ADR deliberately does NOT decide

- Extending cross-lineage seeding to agents (point 4); a later ADR, under a rule.
- Any change to how a harvest is written, copied or confined (ADR-0089 point 3, ADR-0095); unchanged.
- The `latest` shorthand across lineages: `latest` stays a recipe's own newest complete harvest (ADR-0089 point 2); seeding from another recipe's harvest names it by id.

## Consequences

The operator can start an agent from any harvest, a recipe-less one a restart left included, through the launch dialog they already use, choosing the recipe that governs the new agent while the harvest only carries the files forward. ADR-0089's safety holds where it bounded pao capability: the recipe decides profile, tags and account, the harvest is copied not moved, an incomplete harvest is still refused, and the instructions block still tells the agent what it continues and now where it came from.

What lineage-matching also did, though, was keep a recipe's files within that recipe, and lifting it lets the operator carry any harvest's files into any recipe. Those files may hold secrets a run left behind (a `.env`, a token, a transcript) that now reach an agent whose tools and egress may be wider than the one that wrote them. That file-borne exposure is the new risk: it rides in the files, not in any pao capability, and it is why cross-lineage seeding is the operator's alone for now.

Cross-lineage seeding is operator-only for now, because an agent reaching another recipe's harvest is a wider reach than an agent reaching its own lineage, and that wider reach is a decision of its own. This builds on ADR-0089 (the seed it generalizes), 0006 and 0084 (the harvest, and the untagged one a restart leaves), 0095 (the curated harvest), 0065 and 0012 (recipe-as-template and operator authority); it amends ADR-0089 points 2 and 5 and supersedes nothing.
