# ADR 0114: A tag carries its tools' and commands' danger level through the group model, and a group explains itself on the ask

**Status:** Proposed (2026-12-20)

**Builds on:** 0105 (an action carries a green/yellow/red danger level and the mode gates by it, with the ask/auto/skip table, red binding high, and the ask timeout), 0106 (the levels come from named groups the operator owns, a line's level the highest of any program it runs), 0044 (the tag is the single capability primitive, carrying tools, command grants and more), 0065/0012 (a tag or profile carries config, the operator sets it), 0094 (permission modes, most-restrictive-wins), 0004 (the gate), 0090 (what only reads runs unasked), 0007/0056/0027 (shown, set, the approval surfaces). **Relates to:** #478. **Amends:** 0105 and 0106 (both deferred "whether a level or a group may be carried by a tag rather than only by the node config, a later ADR if wanted" — this is that ADR; and 0106's group gains a description field). It does **not** change the levels, the mode-by-level table, red-binding-high, the timeout, or the max rule: those stand exactly as 0105 and 0106 set them.

## Context

ADR-0105 gave the gate the operator's danger axis (green/yellow/red) and the mode-by-level table (ask asks all; `auto` runs green and asks yellow and red; `skip` runs green and yellow and asks red; red binds high in every mode; every ask times out). ADR-0106 made those levels come from **named groups the operator owns**, each group a level and some members, a line's level the highest of any program it runs. Both of these are **node configuration**, and both ADRs, in their "does NOT decide" sections, left the same question open in the same words: whether a level or a group may be carried by a **tag** rather than only by the node config, a later ADR if wanted.

That gap is now felt. A tag (ADR-0044) grants an agent its tools and its command bounds, but it permissions its **tools** the old flat way, a deny-command list and an always-ask, with no group concept and no level, separate from and weaker than the group model the node's commands already use. So the same green/yellow/red reasoning the operator does for commands cannot be attached to the tools a tag grants, and a tool's permission cannot travel with the tag that grants it.

Separately, an approval question shows the operator the raw tool-or-command and its arguments with no plain-language account of what allowing it would do. For a yellow or red action the operator most needs the consequence, not the syntax.

The operator wants three things (#478): a tag's tools to carry the same leveling as commands; tag permissions brought onto the node's group model so tools and commands are one system; and a group to explain itself on the ask.

## Decision

1. **A tag carries danger-level groups for the tools and commands it grants, through the same group model as the node (ADR-0106).** A grant on a tag is placed in a named group with a level, exactly as a node group works; the tag's old flat deny-command and always-ask are replaced by this. This decides the deferral ADR-0105 and ADR-0106 both left open: a group, and so a level, may be carried by a tag, not only by the node config.

2. **A tool declared on a tag carries a level as a command does (ADR-0106), not a separate allow/deny.** Where a tag sets no level for a tool it grants, the tool takes the default the gate already gives it: green for an action the gate can enumerate, and **yellow for an un-enumerable upstream (pao-served) tool unless its node `risk` marks it read-only**, in which case green (ADR-0105 point 6, ADR-0106 point 6, ADR-0090). So tools and commands are configured, grouped and decided one way.

3. **The node's groups and every carried tag's groups compose under the rules already in force.** A tool's or command's level is the **highest** level any source assigns it, the node config's groups and the groups of every tag the agent carries alike, extending ADR-0106 point 4's max rule across sources and consistent with ADR-0094 point 5's most-restrictive-wins. An action named by no group anywhere is green (ADR-0106 point 2). Red still binds high in every mode (ADR-0105 point 2).

4. **The level model is inherited, not restated.** The three levels, the ask/auto/skip mode-by-level table, red being asked in every mode, the ask timeout, and the highest-level-wins rule are exactly ADR-0105 and ADR-0106; this ADR does not alter or re-decide any of them. Its whole addition on the leveling side is that a **tag** may now be a source of a group and a level, beside the node config.

5. **A group carries an optional plain-language description, a new field on the group model (ADR-0106) for command groups and tool groups alike, node-level and tag-level.** On a yellow or red ask, the gate shows the group's description above the raw tool-or-command and its arguments, so the operator sees what allowing it would do, not only its syntax. **A red group MUST carry a description**, since a red action always reaches the operator (ADR-0105 point 2) and is where the consequence matters most; a yellow group's description is optional. The description is the group's, as point 1's grouping is what it hangs on, and it is new for both tools and commands.

6. **Today's tag tool policy migrates onto the model without loss.** A tag's deny-command becomes membership of a red group, its always-ask becomes a yellow group, and a tool with neither takes the default of point 2. The node's groups (ADR-0106) and the existing `exec` rule sets are unchanged. A working config keeps its meaning, with the one behavioural carry-over already set by ADR-0105: a former deny is now a red action that is always **asked** rather than refused outright, denied only on the ask timeout when no operator answers.

## What this ADR deliberately does NOT decide

- The config serialisation for a tag-carried group, a level on a tool, and the description field (the YAML keys, how a tag group spells its members, whether a description may interpolate the action's own arguments or is fixed text). Left to the build, bounded by the points above and by ADR-0106's own open schema question.
- How the approval surfaces (the chat question, action buttons ADR-0027, the UI Approvals page) lay the description out, beyond that it is shown above the raw action on a yellow or red ask.
- The levels, the mode-by-level table, red-binding-high, the ask timeout, the max rule, and what confinement is or when it is required: ADR-0105, ADR-0106 and ADR-0097 stand unchanged.
- Whether a future level beyond the three is ever added: the model is the three the gate works in today.

## Consequences

- A tag's tools and its commands become one permission system, configured the same way as the node's commands, in the group vocabulary of ADR-0106 instead of a flat deny-command and always-ask. A tool gains the grouping, the leveling and the operator's remembered "always" that a command already has, and a tool's permission travels with the tag that grants it.
- The level a tag carries composes with the node's by the max rule already in force, so adding a tag cannot quietly lower an action's level, only raise it; the operator's node-wide classification (ADR-0106's shipped groups, the destructive and the control-plane red) still binds whatever a tag says.
- An approval question for a yellow or red action states its consequence in plain language, so the operator decides on the effect, not by reverse-engineering a tool name and a JSON argument blob. The red-group requirement means no red action reaches the operator without one, and the description serves both a tag tool and a node command through the one group model.
- The migration path keeps every current tag's meaning, so adopting the unified model is not a forced rewrite; a tag that only ever used deny-command and always-ask keeps working, now expressed in the group model, with the single carry-over that a former deny now always asks (ADR-0105) rather than refusing outright.
- This amends only the reach of ADR-0105 and ADR-0106 (a group may be tag-carried, and a group may carry a description); the gate's decision chain, the levels, the mode table and the confinement fence are untouched.
