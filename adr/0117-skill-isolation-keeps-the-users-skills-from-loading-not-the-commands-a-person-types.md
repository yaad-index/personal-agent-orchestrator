# ADR 0117: Skill isolation keeps the user's skills from loading, not the commands a person types

**Status:** Proposed (not built)

**Builds on:** 0033, which supersedes 0025 and keeps its points 2 to 5, cited here by their 0025 numbers (an agent's context comes only from its profile and from pao; the adapter owns isolation; a profile inherits categories by name; a backend that cannot isolate a category refuses), 0070 (a tag's skills are delivered into the working directory and listed in its instruction file), 0097 and 0112 (a confined agent's namespace, and per-agent masks over folders it must not see), 0109 W2 (an unconfined agent has no namespace). **Relates to:** #511. **Amends:** 0033 (how the Claude Code adapter isolates the `skills` category, 0025 point 2 as 0033 keeps it).

## Context

ADR-0025 isolates the `skills` category for Claude Code with `--disable-slash-commands`. That flag does more than keep the user's skills out: it turns off every slash command, the built-ins included. Two things break:

- **pao's own compaction.** pao compacts an agent by typing its compact command (`/compact` by default) into the agent's pane. With slash commands off, the command is unknown and does nothing, so a configured compaction never fires and the agent relies on the backend's automatic compaction alone.
- **The person attached to the pane.** An operator who attaches to an agent's session cannot use `/compact`, `/mcp` or any other built-in.

The isolation the category exists for is about what the agent loads: the node user's own skills and commands, which would add instructions and actions the profile never asked for. The agent itself does not type slash commands, so turning off the entry point adds no isolation from the agent. It only restricts a person who is already at the agent's terminal, and that person has the node user's shell anyway. The restriction belongs on what the agent loads, not on what a person may type.

The user's skills and commands are files in the user's configuration folder (`skills` and `commands` under it), and a confined agent runs in a namespace pao builds. A profile's own skills, in its working directory, and a tag's skills (ADR-0070) are not the user's and are meant to load.

## Decision

1. **pao no longer passes `--disable-slash-commands`.** Built-in slash commands work in every agent. pao's compaction reaches the agent, and a person attached to the pane has the backend's built-ins.

2. **The `skills` category is isolated by keeping the user's skills and commands from loading.** When a profile does not inherit `skills`:
   - **Confined agent:** pao masks the node user's `skills` and `commands` folders, under the user's backend configuration folder, in the agent's namespace, as it masks the folders an agent must not see (ADR-0112). The agent's backend finds none to load, whatever its setting sources.
   - **Any agent:** the account-synced skills stay off, as now.
   - **An agent whose profile does not inherit `settings`:** the backend is started without the user's setting source, as now. That source is also how the backend reads the user's skills, so this alone keeps them out for an unconfined agent.

3. **A combination pao cannot isolate is refused, per ADR-0025 point 4.** An **unconfined** agent whose profile inherits `settings` but not `skills` has neither the mask (no namespace, ADR-0109 W2) nor the setting-source exclusion. It is refused at start, and the configuration check names the category, as for any category a backend cannot shut out. The operator either confines the agent, inherits `skills` too, or stops inheriting `settings`.

4. **The profile's own skills and a tag's skills load.** Before this ADR, the flag also turned off skills in the profile's own working directory, since the backend cannot tell those apart from the user's by the flag. Now they load, as ADR-0025 point 1 intends: a profile's working directory is its own context. A tag's delivered skills (ADR-0070) were listed in the instruction file and are unaffected.

5. **The contract test proves it by loading, not by typing.** ADR-0025 point 5's test gains these cases:
   - a confined agent that does not inherit `skills` reaches none of the user's skills or commands, while a built-in command still runs;
   - pao's compact command reaches the agent and compacts it.

## What this ADR deliberately does NOT decide

- Whether the user's instruction file should also be masked in the namespace. It is already excluded by the adapter's instruction exclusions (ADR-0025 `instructions`), and this ADR does not change that.
- Masks for other backends. Each adapter states how it isolates `skills`, and ADR-0025 point 4 refuses what it cannot.
- Restricting which built-in commands a person at the pane may use. A person at the pane has the node user's shell, so no restriction there is a boundary.

## Consequences

- Configured compaction works again on every agent, and an operator attached to a pane has `/compact`, `/mcp` and the other built-ins.
- Skill isolation is held where it matters: by what the agent can load. For a confined agent the user's skills are physically absent from its view, which is stronger than a flag the backend interprets.
- The one combination with no lever, unconfined plus inheriting settings but not skills, is refused rather than silently weakened.
- A profile's own working-directory skills now load where the flag used to hide them. A profile that relied on that hiding should move such files out of its working directory.
