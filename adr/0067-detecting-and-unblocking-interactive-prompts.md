# ADR 0067: Detecting an interactive prompt and unblocking it through the operator

**Status:** Proposed (2026-11-29)

**Builds on:** 0065 point 15 (a template carries how its backend gets past its own blocking prompts), 0011 (pluggable backends), 0004 (the gate and its operator questions), 0058 (the operator and the permission channel), 0062 (standing authorization). **Amends:** 0065 point 15, turning its reserved follow-up into a concrete design.

## Context

A backend sometimes stops at an interactive prompt: a start-up menu (the Claude Code trust dialog, its first-run theme picker) or a menu mid-run. Today each adapter's Go code lists the start-up prompts it knows (`backend.Prompter`: `{About, Pattern, Keys, Tries}`), and `control.Launch` answers them while polling for ready. Anything else is a silent wait until `ready_timeout`, then a `ReadinessError` with the pane shown, which is how a node's first start hung on the theme picker. Nothing watches a running agent's pane. We want known prompts answered from the template rather than hardcoded, an unknown prompt surfaced to the operator (at start and during a run) so an agent never hangs silently, and the whole thing safe against a pane an agent can shape to look like a menu.

## Decision

1. **Known prompts move to the template.** A template carries `prompts: [{about, match, keys, tries}]`, answered automatically at start and merged after the adapter's built-in defaults, which remain. The theme picker becomes a template entry, so a node no longer has to pre-seed the backend's own config to dodge it.

2. **A template says what this backend's menus look like.** A template carries `blocking: <regex>` describing how a prompt from this backend appears (for example a cursor glyph followed by numbered options). It is how pao recognizes "this pane is waiting on a menu" for a backend whose specific menu it does not know.

3. **An unknown prompt at start goes to the operator; pao never answers one on its own.** When the pane matches `blocking`, no known prompt matched, and the agent is not ready, pao puts a question to the operator (0058): the agent's name, a pane excerpt shown as text, and the options pao parsed from the pane offered as the choices, plus "leave it" and "stop the agent". The keys of the chosen option are sent into the pane. With no answer the agent stays stopped, as today. Only an operator may answer, the same rule as a gate question (0004).

4. **The same watch runs during a run.** While an agent appears stuck — its pane matches `blocking` and its transcript has not advanced for a configured interval — pao raises the same operator question, once per distinct prompt, so a mid-run menu does not hang the agent silently either.

5. **A pane is untrusted content, and that bounds the whole mechanism.** An agent's own output can draw something that reads as a menu, so pao never acts on a pane by itself: it shows the excerpt to the operator as text, the operator decides, and pao sends only keys it derived from options it parsed, never free text into a pane. The worst a forged menu can do is raise a question to the operator; it can neither answer itself nor get arbitrary input into the pane.

## What this ADR deliberately does NOT decide

The exact `blocking` regex for each backend and the grammar of the pane-option parser (implementation); the stuck interval's default and whether it is per-template; the UI's exact rendering of the question and its option buttons; and whether an identical prompt seen again is ever auto-answered from a prior operator choice (it is not, for now: each distinct prompt asks).

## Consequences

An agent no longer hangs silently on a menu it does not know, at start or mid-run; the operator is asked, with the pane as evidence and the parsed options as the only choices. Known menus become a template's data rather than adapter code, so handling a new backend's or a new menu's prompt is configuration, and the theme-picker pre-seed workaround goes away. The cost is a pane watcher during a run and a per-backend `blocking` pattern to maintain. The safety rests entirely on treating the pane as untrusted throughout: the operator decides, only parsed option keys go into the pane, never free text, and the worst case is a spurious question. The work lands in slices: P1, known prompts in the template (mechanical, builds in parallel); P2, an unknown prompt at start to the operator; P3, the same watch during a run.
