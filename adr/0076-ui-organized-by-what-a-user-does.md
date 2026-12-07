# ADR 0076: The UI is organized around what a user does, not around pao's object model

**Status:** Proposed (2026-12-07)

**Builds on:** 0047 (the UI is the primary surface for setup), 0039 (the UI is a core piece pao owns), 0056 (the UI answers the gate and watches agents), 0044 (the tag as the capability primitive), 0012 (the access matrix), 0058 (a channel is one owner's conversation). **Amends:** nothing in the model; it constrains how the existing UI presents it. **Supersedes:** nothing.

## Context

The UI today has about twenty-five pages, and almost every one is named after a pao internal object: Access, Tags, Bindings, Profiles, Templates, Recipes, Harvests, Nodes, Triggers, and so on. The UI is a one-to-one window onto the data model, so a person using it navigates pao's internals rather than what they are trying to do. The result reads as a tool a developer built to get things through: it is legible to someone who already knows the model and confusing to someone who does not, the operator included. The concrete bar this fails is a **non-technical operator** (a second person meant to use pao, not just its author): the access page reads as a raw matrix, and the channels page does not make who owns what clear. This ADR fixes how the UI is organized so it is legible to that person. It changes presentation only; the model (ADR-0044, ADR-0012, and the rest) is untouched.

## Decision

1. **The default surface is organized by what a user does, not by pao's objects.** The top-level navigation is a small set of **outcome-oriented views** — what my agents are and what each can do; conversations and channels; tasks; approvals; the live watch — each answering a question a user has, not mirroring a table. The object-model pages (Tags, Bindings, Profiles, Templates, Recipes, raw Access, Nodes, Harvests) are **not the default surface**: they move behind an **Advanced** area for power users, reachable but not in the main path.

2. **A page shows the relationship, not the raw record.** Where the model is a join or a matrix, the page states the relationship in a form a person reads: the access view says "who can do what" as readable statements (a subject, what it can do, where), not a grid of cells; the channels view shows, at a glance, the **owner**, the members, and which agent answers. The test is that the page answers the user's question ("who can do what", "who owns this channel") rather than presenting the data structure behind it.

3. **Plain language on the default surface; the model's vocabulary stays in Advanced and the API.** pao's internal terms — tag, grant, standing authorization, capability, binding — are not the words the default surface leads with; it says what they mean for the user ("what it can do", "who can use it", "runs on its own"). The precise terms remain available in the Advanced area, in detail views, and unchanged in the config and API, so nothing is dumbed away, it is only not the first thing a newcomer meets.

4. **The bar is a non-technical operator.** Every default-surface page is judged by "would someone who does not know pao's internals understand this page and do the thing they came to do". This is the acceptance test for the redesign, applied page by page. It raises the bar from the current author-facing state; it does not narrow who may use the UI (a power user keeps the Advanced area and the full model).

5. **This is presentation, and it removes no capability and changes no model.** The reorganization sits over the same objects and the same access rules: it is a view layer, so ADR-0044's tags, ADR-0012's matrix, ADR-0058's channel ownership and every gated action are exactly as they were. It stays within the UI's existing bounds — private, access-gated, localhost by default (ADR-0047 point 5) — and within what the UI already does: set up channels, sources and profiles (ADR-0047), answer the gate and watch agents (ADR-0056). It adds no new authority to the UI.

## What this ADR deliberately does NOT decide

The concrete visual design — components, typography, colour, layout — and the styling system. The exact final set of top-level views and their routes, and which object-page becomes an Advanced entry versus folds into an outcome view (worked page by page in the build, under the point 4 test). The wording of each plain-language label. How the Advanced area is gated or disclosed. Any change to the model, the access rules, or what the UI is permitted to do, none of which this ADR touches. These are the build and the render-review that follow, not this decision.

## Consequences

The UI becomes legible to a non-technical operator: the default surface answers what a person is trying to do, the relationships that were raw matrices read as sentences, and pao's vocabulary stops being the first thing a newcomer meets, while a power user keeps the full object model in an Advanced area. Nothing about capabilities, access or the data model changes — this is a presentation layer over the same objects, within the UI's existing private, gated, localhost bounds. The cost is that presentation layer: a set of outcome-oriented views and readable relationship displays to design and maintain over the object pages, and the page-by-page judgment of what belongs on the default surface versus Advanced, which the point 4 test ("would a non-technical operator understand this") is there to settle. The build implements it and each UI change is render-reviewed against that test; this ADR fixes only that the organizing principle is the user's goal, not pao's object model.
