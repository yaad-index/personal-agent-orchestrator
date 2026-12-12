# ADR 0095: The operator may curate a harvest, and every change is marked

**Status:** Proposed (2026-12-12)

**Builds on:** 0006, 0089, 0084, 0092, 0005, 0013. **Amends:** 0006 point 4 (a harvest is no longer only what the run left: the operator may add to, delete from and label it, and a seed restores its current contents; every operator change is marked, so what the run left stays distinguishable); 0089 (a seeded agent's instruction note no longer tells the agent its workdir is the run's output exactly as it left it: when the harvest was curated after the run, the note says so and when, point 4). **Supersedes:** nothing.

## Context

ADR-0006 point 4 writes a killed agent's outputs to the harvest store so nothing is lost to teardown, and a later launch can seed from a harvest (ADR-0089). Until now a harvest is only what the run left: it is read, downloaded, inspected, or deleted whole, each operator-only, but never changed in part.

The operator wants to curate the store directly from the management UI: open and read a file in place, add a file, delete a single file, give a harvest a readable label, and see which harvest a run was seeded from ("what was harvested on top of what"). That makes a harvest mutable where it was the fixed record of a run, so the change needs stating: what stays true, who may do it, and how a seed stays honest.

## Decision

1. **The operator may add a file to, delete a file from, and label a harvest.** These are operator-only, like deleting a whole harvest (ADR-0006 point 4, ADR-0005): an agent never curates a harvest, its own or another's.

2. **An add never overwrites, and there is no in-place edit.** A file added under a name that already exists is refused, not silently replaced, so curation is add-or-remove and never a quiet rewrite. The store's existing file-count and byte limits apply to an add, and the manifest is rewritten atomically, so a harvest is never left half-changed.

3. **Every operator change is marked on the harvest.** An add, a delete and a label each record who made the change and when, kept with the harvest. So a harvest carries both what the run left and what the operator changed, and the two never blur: a later reader, and a seed, can tell an operator-added file from a run's own.

4. **A seed restores the harvest's current contents, marked changes included, and says so.** ADR-0089's seed-from-a-harvest reads the harvest as it now stands, so a curated harvest seeds its curated contents. Because point 3 marks every change, a seed is never silently different from what the run left; the difference is on the record. ADR-0089's seeded-agent instruction note, which told the agent its workdir is what that run left as it left it, is amended here: when the harvest was curated after its run, the note tells the agent so and when, so the note is never false against a curated harvest.

5. **A label names a harvest; the id is unchanged.** The operator sets or clears a human-readable label. The harvest's id is what a seed and the seed-parent (point 6) refer to, so it never changes; the label is only for the operator to read, and renaming is relabeling.

6. **A harvest records the harvest it was seeded from (its seed-parent).** A spawn that seeds from a harvest records that harvest's id on the temporary agent (ADR-0051, 0093), and the kill writes it into the new harvest's manifest, so the store forms a tree by seeding: each harvest names the one it was harvested on top of. This seed-parent relation is **not** ADR-0089's lineage, which is the chain of a recipe's own harvests; they are different relations and this ADR does not call the seed-parent one "lineage". A harvest made before this records no seed-parent and reads as a root.

7. **Curation is this node's harvests only, for now.** Add, delete-file and label act on harvests held by the node that serves the request; they are not carried over the mesh (ADR-0013). Reading, downloading and deleting a whole harvest reach other nodes as before. A harvest read over the mesh from another node comes back without its seed-parent, label and change log, which are the holding node's, so a remote harvest reads as an unlabeled root with no marked changes until the mesh carries those fields. Cross-node curation is deferred.

## What this ADR deliberately does NOT decide

- The store's on-disk manifest format and where the marks and the seed-parent id live (ADR-0006 deferred the store format); implementation.
- The read-in-page rendering rule (escaped text only, a size cap, never HTML, so agent content never renders as markup in the UI origin): a UI safety detail settled in the build, not here.
- Cross-node curation over the mesh (point 7); a later ADR if wanted.
- Whether operator-added files and run outputs are retained differently; they are kept alike until a harvest is pruned.

## Consequences

The operator can curate the harvest store from the UI, fixing what a run left or seeding a next run from a hand-adjusted set, which is what the harvest manager needs. A harvest stops being only the record of a run, but it does not stop being auditable: every operator change is marked, an add never overwrites, and a seed reflects the current contents with the changes on the record, so ADR-0006 point 4's promise that a run's outputs are not lost still holds and nothing is silently rewritten under it. The seed-parent record makes "what was harvested on top of what" answerable, which it was not before.

The cost is that the harvest store is now a mutable, operator-owned surface rather than an append-on-kill log, which is why curation is operator-only, marked, non-overwriting, size-bounded, atomic, and this-node-only. This builds on ADR-0006 (the harvest store), 0089 (seed-from-a-harvest), 0084 and 0092 (a restart's and an end's handling of a temporary agent and its harvest), 0005 (operator-only access) and 0013 (the mesh boundary); it amends ADR-0006 point 4 and ADR-0089's seeded-agent note, and supersedes nothing.
