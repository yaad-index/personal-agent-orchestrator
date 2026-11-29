# ADR 0067: Detecting an interactive prompt and unblocking it through the operator

**Status:** Accepted (2026-11-29)

**Builds on:** 0065 point 15 (a template carries how its backend gets past its own blocking prompts), 0011 (pluggable backends), 0004 (the gate and its operator questions), 0058 (the operator and the permission channel), 0062 (standing authorization). **Amends:** 0065 point 15, turning its reserved follow-up into a concrete design.

## Context

A backend sometimes stops at an interactive prompt: a start-up menu (the Claude Code trust dialog, its first-run theme picker) or a menu mid-run. Today each adapter's Go code lists the start-up prompts it knows (`backend.Prompter`: `{About, Pattern, Keys, Tries}`), and `control.Launch` answers them while polling for ready. Anything else is a silent wait until `ready_timeout`, then a `ReadinessError` with the pane shown, which is how a node's first start hung on the theme picker. Nothing watches a running agent's pane. We want known prompts answered from the template rather than hardcoded, an unknown prompt surfaced to the operator (at start and during a run) so an agent never hangs silently, and the whole thing safe against a pane an agent can shape to look like a menu.

## Decision

1. **Known prompts move to the template.** A template carries `prompts: [{about, match, keys, tries}]`, answered automatically at start and merged after the adapter's built-in defaults, which remain. The theme picker becomes a template entry, so a node no longer has to pre-seed the backend's own config to dodge it.

2. **A template says what this backend's menus look like.** A template carries `blocking: <regex>` describing how a prompt from this backend appears (for example a cursor glyph followed by numbered options). It is how pao recognizes "this pane is waiting on a menu" for a backend whose specific menu it does not know.

3. **An unknown prompt at start goes to the operator; pao never answers one on its own.** When the pane matches `blocking`, no known prompt matched, and the agent is not ready, pao puts a question to the operator (0058): the agent's name, the pane excerpt shown raw, and the options pao parsed from the pane as the choices, each shown with the exact keys it would send, plus "leave it" and "stop the agent". The keys of the chosen option are sent into the pane. With no answer the agent stays not ready, as today; an unattended run (0062) waits for the operator here too, since an interactive prompt is never auto-answered under standing authorization. Only an operator may answer, the same rule as a gate question (0004).

4. **The same watch runs during a run.** While an agent appears stuck — its pane matches `blocking` and its transcript has not advanced for a configured interval — pao raises the same operator question, once per distinct prompt, so a mid-run menu does not hang the agent silently either.

5. **A pane is untrusted content, and the mechanism is bounded because keys act on real focus, not on the menu as drawn.** An agent's own output can draw something that reads as a menu, and a chosen key acts on whatever truly has focus, so a forged menu could try to steer the operator into sending keys that land on something other than the prompt they appear to answer. Three bounds hold that in: pao sends only a restricted key set (named navigation keys, Enter, Escape, or a single letter or digit, never text or a control key); the operator's question shows the exact keys each option would send, beside its label, over the raw pane excerpt; and the operator, not pao, decides. pao never sends free text into a pane.

6. **pao re-checks the pane immediately before sending, so an answer cannot land on a changed pane.** Between the question and the operator's answer the pane can change, most dangerously mid-run, where keys meant for a prompt that is gone would become a message to the agent. pao sends the chosen keys only if the pane still matches `blocking` with the same parsed options; otherwise it sends nothing and tells the operator the prompt changed.

## What this ADR deliberately does NOT decide

The exact `blocking` regex for each backend and the grammar of the pane-option parser (implementation); the stuck interval's default and whether it is per-template; the UI's exact rendering of the question and its option buttons; and whether an identical prompt seen again is ever auto-answered from a prior operator choice (it is not, for now: each distinct prompt asks).

## Consequences

An agent no longer hangs silently on a menu it does not know, at start or mid-run; the operator is asked, with the pane as evidence and the parsed options as the only choices. Known menus become a template's data rather than adapter code, so handling a new backend's or a new menu's prompt is configuration, and the theme-picker pre-seed workaround goes away. The cost is a pane watcher during a run and a per-backend `blocking` pattern to maintain. The safety rests on treating the pane as untrusted throughout: the keys for a chosen option come from a fixed, pao-chosen set tied to its position, never a string read from the pane; each option's exact keys are shown beside its label over the raw excerpt; the operator, not pao, decides; and pao re-checks the pane still matches before it sends, or sends nothing (point 6). The work lands in slices: P1, known prompts in the template (mechanical, builds in parallel); P2, an unknown prompt at start to the operator; P3, the same watch during a run.
