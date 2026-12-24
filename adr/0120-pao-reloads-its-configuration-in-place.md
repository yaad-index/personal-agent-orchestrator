# ADR 0120: pao reloads its configuration in place

**Status:** Implemented for `pao reload` and SIGHUP. Channel changes and changes to registered agent definitions still need a daemon restart. See [running pao](../docs/running.md#reloading-the-configuration).

**Builds on:** 0051 (an agent outlives the daemon; what lived only in the old process is lost, and the loss is stated), 0055 and 0082 (settings managed from the UI, and which need a restart), 0065 and 0068 (tags, templates, recipes, and tags read afresh at an agent's next call), 0106 and 0114 (danger groups). **Relates to:** #507, #508.

## Context

A change to the configuration (a tag, a recipe, a danger group, a channel) takes effect only when the daemon restarts. A restart drops every standing agent's MCP session: the agent keeps running in its tmux session, but its calls to pao's tools fail until it is restarted itself (#508 showed the old session answers 404). So a routine configuration edit cuts off the running agents.

The daemon reads its configuration once, at start, and many parts of it keep their own copy of what they read. There is no reload of any kind today.

## Decision

1. **pao reloads its configuration in place, without restarting the process.** The operator asks for it by `pao reload` or the UI, and `SIGHUP` does the same. The listening socket, the MCP sessions and the running agents are untouched.

2. **A reload is all or nothing.** The new configuration is read and checked whole, as `pao config check` does. If it does not load, nothing changes and the reason is reported. Nothing is ever applied in part.

3. **Each setting is reloadable or restart-only, and that is fixed in code.**
   - **Reloadable:** tags and their bundles, templates and recipes, danger groups and the gate's settings, priorities, the profile defaults, and the channels the UI already manages.
   - **Restart-only:** what the process is built around, such as the listen address, the state directory, the mesh, the tmux socket and the backend table.

   A reload whose difference touches a restart-only setting is refused as a whole. The refusal names those settings, so the operator restarts knowingly.

4. **The new configuration replaces the old at one moment.** Every part of pao that reads configuration reads the current version, never a copy taken at start. A spawn, dispatch or gate decision already under way finishes on the version it began with.

5. **A running agent gets a change when it can take it.**
   - What is read afresh at each call (an agent's tags, a tag's tools and groups, the gate's groups) applies from its next call, as tag edits already do (ADR-0068).
   - What is fixed when an agent starts (its backend's launch options, the tools it has, its mounts, its memory folder) applies at its next start. Until then the agent is shown with the change pending.
   - A configured agent whose definition was removed keeps running, is flagged, and is not restarted.

6. **A reload is reported.** It is logged with what changed, and the operator is told what applied now and what waits for an agent's restart.

## What this ADR deliberately does NOT decide

- Replacing the binary, which still needs a process restart (#508 covers its effect on agents).
- Reloading the mesh configuration.
- Watching the configuration file and reloading on its own; a reload is always asked for.

## Consequences

- A configuration edit no longer cuts off the running agents; only a binary upgrade or a restart-only setting does.
- The operator always knows whether an edit applied, waits for an agent's restart, or needs a restart of the node.
- The build has to move every reader of configuration onto the one current version. A reader left on its own copy would look reloaded and not be, so each needs a test.
