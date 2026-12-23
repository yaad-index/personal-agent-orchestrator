# ADR 0119: An agent's backend tools may be all off, or kept to a list

**Status:** Implemented

**Builds on:** 0025 and 0033 (the adapter owns what a backend loads, and refuses a profile it cannot honour), 0077 (the rest of pao never names a backend's own tools), 0065 (a template, an agent and a recipe), 0068 (a temporary agent's settings come from its recipe). **Relates to:** #370, #179 (which added `tools.disable`).

## Context

An agent comes up with every one of its backend's built-in tools. The only way to remove them is `tools.disable` (#179): a list naming each tool to turn off, by the backend's own name, set in the node's profile defaults or a template, a set list replacing the default. It has no ADR. Three things are wrong with it for an operator who wants a lean agent:

- Every unwanted tool must be named, so a minimal agent needs a long list in one backend's vocabulary, which drifts when the backend adds tools.
- There is no "keep only these".
- It is visible nowhere but the config file.

Claude Code itself can take an allow-list of its built-in tools at start, so a "keep only" form has a native lever there.

## Decision

1. **A profile's `tools` takes one of three forms.** Each is set in the node's defaults or a template, as `disable` is today, and the profile's replaces the default.
   - `disable: [names]`: these are off (unchanged).
   - `disable: all`: every built-in tool is off.
   - `keep: [names]`: only these are on.

   `keep` and `disable` together are refused at load. With none set, all tools are on, as now.

2. **The adapter turns the form into the backend's own lever** and owns that lever, as it owns its other launch options (ADR-0025 point 2), so a profile cannot set it itself. A backend whose adapter cannot honour a form refuses the profile, as for any isolation it cannot keep (ADR-0025 point 4).

3. **The adapter lists its backend's built-in tools.** A tool named in `disable` or `keep` that the backend does not have is refused at load. The UI and the configuration check can show what an agent has without the rest of pao naming a backend's tools (ADR-0077).

4. **Tools pao itself relies on stay on.** The adapter declares the built-in tools without which pao's own tools cannot be reached, for example a tool search the backend needs to load pao's tools on demand. `disable: all` and `keep` leave those on, and the configuration check says it kept them. A form that would remove one is not an error, but it is not obeyed for that tool.

5. **What an agent has is shown.** The Agents page, and the launch form for a temporary agent, show the agent's effective built-in tools and which setting removed the rest. It is read-only here; the setting stays in the template and the defaults.

6. **A recipe may carry the form too,** for the temporary agents it launches, replacing its template's. Nothing changes by default: a recipe that sets nothing gets its template's tools as now.

## What this ADR deliberately does NOT decide

- pao's own tools, which a tag gives (ADR-0065). This is only the backend's built-in tools.
- Gating a tool per call, which stays the gate's.
- Editing the setting from the UI.
- A leaner default for all temporary agents. Point 6 lets a recipe choose one; a node-wide change of default is a separate decision.

## Consequences

- A minimal agent is one line, `keep: [Read, Grep]` or `disable: all`, in place of an exhaustive list that drifts.
- A misspelt or foreign tool name is caught at load, not silently ignored.
- An agent cannot lose the tools pao needs to reach it by a blanket setting.
- `disable` as written today keeps its meaning, so no configuration changes on upgrade.
