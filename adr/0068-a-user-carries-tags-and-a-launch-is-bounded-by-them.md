# ADR 0068: A user carries tags, a launch is bounded by them, and a template's tags are a floor

**Status:** Implemented, amended by ADR-0078, ADR-0107

**Builds on:** 0065 (templates, instances and tags as bundles), 0006 (temporary agents and their recipes), 0036 point 3 and 0037 (a task dispatched by its tags, to a running agent or a one-off), 0041 (task-agents are instances of templates), 0060 points 3 and 4 (a task no stronger than its owner, checked afresh, paused and shown), 0012 (humans as subjects; grants), 0022 (operator subjects), 0004 (the gate). **Amends:** 0065 points 2, 3, 8 (a one-off's tags), 9 (replaced for users; for agents it adds a carry bound) and 10; 0036 point 3; 0041 point 2. **Supersedes:** nothing.

## Context

0065 made a tag one primitive, a bundle that may hold tools and their rules or nothing, carried by agents and required by tasks. It kept people out of it: a person never carries a tag, and "a person holds a tag" was defined as a reach grant (0065 points 3 and 9). Three problems follow from the model and from the code built on it.

- **Holding is borrowed from reaching.** Whether a user may give a tag, launch an agent with it, or own a task that needs it is decided by whether their grants reach agents carrying it. Reach and the right to confer are two different questions, and for a user a single grant answers both.
- **A one-off is not scoped by its task.** A task no running agent can take runs on a one-off started from a recipe whose tags include every tag of the task (0036 point 3). The one-off carries the recipe's tags, which may be more than the task's. The check at spawn passes when the owner holds any one of the recipe's tags, not each of them. And a task that no recipe covers waits, even where a template could run it with the task's tags added.
- **An agent's tags are fixed until a restart.** 0065 point 10 reads an instance's own tags at node start only, so a tag cannot be taken from a running agent without restarting the node.

Separately, a template asking a backend to turn off tools it cannot turn off is refused only when an agent is launched from it, not when the template is accepted, so the refusal comes late and far from its cause (#194).

## Decision

1. **A tag is a label and nothing more.** A tag may resolve to tools, secrets, command grants or another capability through its bundle (0065 point 1), or to nothing at all: `opus`, used to choose a template, grants nothing. pao has one kind of tag. It does not divide tags into attributes and capabilities, and no rule here or in 0065 is lighter for a tag because it resolves to nothing. 0065 point 2's "identity tag" and "capability tag" are descriptions of what a tag happens to resolve to, not kinds pao tells apart.

2. **Templates, agents and users all carry tags.** A template may carry any tags, including ones that resolve to capability. An agent carries tags (0065 point 5). A user, a human subject (0012, 0022), now carries tags too, held on the user's record and set the way an agent's are (point 7). This amends 0065 point 3: a human's reach to agents and tools is still by grant, but a human now carries tags.

3. **A subject's tags are its ceiling; it can give only what it holds.** A subject may launch an agent, create a task or trigger, or put a tag on anything, only with tags it holds, so nothing it makes is stronger than itself. Each tag is checked on its own: holding one tag of a set never stands in for the others. What holding means differs between users and agents:
   - **A user holds a tag when it carries it.** This replaces 0065 point 9's definition by reach, for users. A user without `opus` cannot launch from a template that carries `opus`; a user without `ha` cannot launch an agent with `ha`.
   - **An agent holds a tag only when it both carries it and is granted it.** The grant is the one that decides the act today: a spawn grant on the tag to launch with it, a route grant on the tag to own a task that needs it (0065 point 9). Carrying a tag lets an agent use it, never by itself give it, so the use-versus-give line 0065 point 8 drew for agents stays. Adding the carry bound means an agent never gives a tag it does not have, even when a grant would allow it. So an agent's power to give is never wider than it is today, and never wider than its own tags.

4. **The operator holds every tag.** The operator, and a human subject flagged as the operator (0022), holds every tag for the purpose of point 3 and passes every ceiling check. Holding is about what a subject may give, not what it may reach. 0012 point 2 stands: the operator still reaches only what it is granted, and its own tool calls still go through its grants (0065 point 3).

5. **A template's tags are a floor; a launch may add tags but not remove them.** An agent launched from a template carries the template's tags plus the tags the launch adds, and nothing else. A launch never removes a template's tag. The launcher must hold every tag of that set, the template's included: a template is not a way to a tag the launcher lacks. Choosing a template is how a pure selection tag such as `opus` takes effect, because the template that carries it is the one that runs that model.

6. **A one-off runs with its template's floor plus its task's tags, bounded by the task's owner.** When no running agent can take a task (0036 point 3, 0037), pao launches a one-off for it. pao may launch it from any template that can start a temporary agent (one that carries a workdir source, 0065 point 7). The task no longer needs a recipe that already carries all its tags. The one-off carries exactly that template's tags plus the task's tags. Among the templates whose tags the owner holds, pao picks:
   - first, the one whose own tags cover the most of the task's tags, so a selection tag on the task picks the template that carries it;
   - then the one with the fewest tags the task does not ask for, so the one-off carries as little beyond its task as there is a template for;
   - then the one first by name.

   The owner must hold every tag the one-off will carry. This is checked when the one-off is launched, read afresh, and again at each dispatch (0060 point 3). The launch is the owner's own, judged by access and the gate as theirs (0006). When no template can be used, because the owner does not hold some template's tags or no template has budget headroom, the task waits with the reason in its log, and the operator is told once. It is not left silently waiting. A task whose owner no longer holds one of the task's own tags is paused and shown, as 0060 point 4 says. When the task is over, the one-off is removed, as today.

7. **An agent's or a user's tags may change at runtime, through the operator's surface only.** Tags may be added to or removed from a running agent, or a user, without a restart. This amends 0065 point 10. Only the operator's own surface (the local command line and API) changes them. No user and no agent is given the right to change tags: the operator already holds every tag (point 4), and a delegated right to change tags is left until a real need for one appears.
   - No agent changes its own tags.
   - A change is written to the record it changes, the instance file or the user's record, so a restart neither undoes a removal nor drops an addition.
   - A change takes effect at the agent's next call, as grants and bundles already do (0065 point 10). Where a running task needs a tag its agent no longer carries, that run is paused and the operator told (0060 point 4).

8. **A template that asks for what its backend cannot do is refused when it is accepted.** A template that turns off tools its backend cannot turn off is refused when it is loaded from configuration, saved through the UI, or added as a recipe, with the same check that refuses it at launch today. The check at launch stays, so a template that slipped past is still refused before any agent starts with its tools on (#194).

## What this ADR deliberately does NOT decide

- The schema of a user's tags on the subject record.
- The exact command-line and API surface for changing tags, and whether the UI offers it as part of the operator's surface.
- Whether the operator is told of every runtime tag change, or only of a change that pauses a run.
- The exact wording of the one-off waiting notice.
- How existing reach grants are converted. A node loading a configuration where a subject's reach grant stood in for holding a tag converts it once into a carried tag, with a log of each, or refuses with a clear message. It never quietly changes what a subject may give (0065 point 14).

## Consequences

- A user's power to give is one list on the user, and reading it answers what they may launch, own or give. An agent's is the overlap of its tags and its grants, so a capability an agent carries for its own use is not one it can pass to a child or an owned task unless it is also granted that tag.
- A one-off carries its task's tags and the least template floor available. It no longer carries a recipe's extra tags without its owner holding each one, and a task no longer waits only because no recipe already carries its tags.
- Runtime tag changes make revocation immediate, without a restart.
- Only the operator changes tags at runtime, so no user or agent can widen another's tags, or its own, after launch. Delegating that right to anyone else would be a later ADR.
- A launcher that later loses a tag does not strip the agents it launched. Those are instances with their own tags, changed under point 7. A task's own tags stay checked against its owner at every dispatch and per call.
- 0036 point 3's "a one-off carrying them" now reads as point 6 here. 0041 point 2's template is the template of point 5, whose tags are a floor its instances may add to.
