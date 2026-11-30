# ADR 0068: A user carries tags, a launch is bounded by them, and a template's tags are a floor

**Status:** Proposed

**Builds on:** 0065 (templates, instances and tags as bundles), 0006 (temporary agents and their recipes), 0036 point 3 and 0037 (a task dispatched by its tags, to a running agent or a one-off), 0041 (task-agents are instances of templates), 0060 points 3 and 4 (a task no stronger than its owner, checked afresh, paused and shown), 0012 (humans as subjects; grants), 0022 (operator subjects), 0004 (the gate). **Amends:** 0065 points 2, 3, 8, 9 and 10; 0036 point 3; 0041 point 2. **Supersedes:** nothing.

## Context

0065 made a tag one primitive, a bundle that may hold tools and their rules or nothing, carried by agents and required by tasks. It kept people out of it: a person never carries a tag, and "a person holds a tag" was defined as a reach grant (0065 points 3 and 9). Three problems follow from the model and from the code built on it.

- **Holding is borrowed from reaching.** Whether a user may give a tag, launch an agent with it, or own a task that needs it is decided by whether their grants reach agents carrying it. Reach and the right to confer are two different questions, and a single grant answers both.
- **A one-off is not scoped by its task.** A task no running agent can take runs on a one-off started from a recipe whose tags include every tag of the task (0036 point 3). The one-off carries the recipe's tags, which may be more than the task's. The check at spawn passes when the owner holds any one of the recipe's tags, not each of them. And a task that no recipe covers waits, even where a template could run it with the task's tags added.
- **An agent's tags are fixed until a restart.** 0065 point 10 reads an instance's own tags at node start only, so a tag cannot be taken from a running agent without restarting the node, and there is no capability for changing tags at all.

Separately, a template asking a backend to turn off tools it cannot turn off is refused only when an agent is launched from it, not when the template is accepted, so the refusal comes late and far from its cause (#194).

## Decision

1. **A tag is a label and nothing more.** A tag may resolve to tools, secrets, command grants or another capability through its bundle (0065 point 1), or to nothing at all: `opus`, used to choose a template, grants nothing. pao has one kind of tag. It does not divide tags into attributes and capabilities, and no rule here or in 0065 is lighter for a tag because it resolves to nothing. 0065 point 2's "identity tag" and "capability tag" are descriptions of what a tag happens to resolve to, not kinds pao tells apart.

2. **Templates, agents and users all carry tags.** A template may carry any tags, including ones that resolve to capability. An agent carries tags (0065 point 5). A user, a human subject (0012, 0022), now carries tags too, held on the user's record and set the way an agent's are (point 7). This amends 0065 point 3: a human's reach to agents and tools is still by grant, but a human now carries tags.

3. **A subject's tags are its ceiling; it can give only what it holds.** A subject *holds* a tag when it carries it. This replaces 0065 point 9's definition by reach, and it holds for every subject: a user, and an agent acting as a launcher, task owner or tag changer. A subject may launch an agent, create a task or trigger, or put a tag on anything, only with tags it holds, so nothing it makes is stronger than itself. A user without `opus` cannot launch from a template that carries `opus`; a user without `ha` cannot launch an agent with `ha`. Each tag is checked on its own: holding one tag of a set never stands in for the others.

4. **The operator holds every tag.** The operator, and a human subject flagged as the operator (0022), holds every tag for the purpose of point 3 and passes every ceiling check. Holding is about what a subject may give, not what it may reach. 0012 point 2 stands: the operator still reaches only what it is granted, and its own tool calls still go through its grants (0065 point 3).

5. **A template's tags are a floor; a launch may add tags but not remove them.** An agent launched from a template carries the template's tags plus the tags the launch adds, and nothing else. A launch never removes a template's tag. The launcher must hold every tag of that set, the template's included: a template is not a way to a tag the launcher lacks. Choosing a template is how a pure selection tag such as `opus` takes effect, because the template that carries it is the one that runs that model.

6. **A one-off runs with its template's floor plus its task's tags, bounded by the task's owner.** When no running agent can take a task (0036 point 3, 0037), pao launches a one-off for it. pao may launch it from any template that can start a temporary agent (one that carries a workdir source, 0065 point 7). The task no longer needs a recipe that already carries all its tags. The one-off carries exactly that template's tags plus the task's tags. Among the templates whose tags the owner holds, pao picks:
   - first, the one whose own tags cover the most of the task's tags, so a selection tag on the task picks the template that carries it;
   - then the one with the fewest tags the task does not ask for, so the one-off carries as little beyond its task as there is a template for;
   - then the one first by name.

   The owner must hold every tag the one-off will carry. This is checked when the one-off is launched, read afresh, and again at each dispatch (0060 point 3). The launch is the owner's own, judged by access and the gate as theirs (0006). When no template can be used, because the owner does not hold some template's tags or no template has budget headroom, the task waits with the reason in its log, and the operator is told once. It is not left silently waiting. A task whose owner no longer holds one of the task's own tags is paused and shown, as 0060 point 4 says. When the task is over, the one-off is removed, as today.

7. **An agent's or a user's tags may change at runtime, and changing them is a capability.** Tags may be added to or removed from a running agent, or a user, without a restart. This amends 0065 point 10. Changing tags is allowed through the operator's own surface (the local command line and API), or by a subject that carries the tag-changing tag, a tag the node's configuration names (for example `admin`). The tag-changing tag is an ordinary tag. It may be carried by a user or an agent, it is given under point 3 like any other, and it resolves to nothing but this right.
   - A changer other than the operator may add or remove only tags it holds. Taking a tag away is bounded like giving one, because removing a tag can redirect work as surely as adding one: removing `main` changes which agent a person's tasks go to.
   - No agent changes its own tags.
   - A change is written to the record it changes, the instance file or the user's record, so a restart neither undoes a removal nor drops an addition.
   - A change takes effect at the agent's next call, as grants and bundles already do (0065 point 10). Where a running task needs a tag its agent no longer carries, that run is paused and the operator told (0060 point 4).

8. **A template that asks for what its backend cannot do is refused when it is accepted.** A template that turns off tools its backend cannot turn off is refused when it is loaded from configuration, saved through the UI, or added as a recipe, with the same check that refuses it at launch today. The check at launch stays, so a template that slipped past is still refused before any agent starts with its tools on (#194).

## What this ADR deliberately does NOT decide

- The schema of a user's tags on the subject record, and the name of the configuration key that names the tag-changing tag.
- The command-line, API and UI surface for changing tags.
- Whether the operator is told of every runtime tag change, or only of a change that pauses a run.
- The exact wording of the one-off waiting notice.
- How existing reach grants are converted. A node loading a configuration where a subject's reach grant stood in for holding a tag converts it once into a carried tag, with a log of each, or refuses with a clear message. It never quietly changes what a subject may give (0065 point 14).

## Consequences

- A user's power to give is one list on the user, and reading it answers what they may launch, own or give.
- A one-off carries its task's tags and the least template floor available. It no longer carries a recipe's extra tags without its owner holding each one, and a task no longer waits only because no recipe already carries its tags.
- Runtime tag changes make revocation immediate, without a restart.
- Who may change tags is now load-bearing, and it is held by a tag anyone with that tag can give. The operator gives it deliberately, and the no-self-change rule keeps an agent from widening itself.
- A launcher that later loses a tag does not strip the agents it launched. Those are instances with their own tags, changed under point 7. A task's own tags stay checked against its owner at every dispatch and per call.
- 0036 point 3's "a one-off carrying them" now reads as point 6 here. 0041 point 2's template is the template of point 5, whose tags are a floor its instances may add to.
