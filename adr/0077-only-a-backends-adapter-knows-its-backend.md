# ADR 0077: Only a backend's adapter knows its backend

**Status:** Proposed (2026-12-08)

**Builds on:** 0011, 0025, 0033, 0035, 0037, 0049, 0052, 0069, 0004. **Amends:** 0052 point 3 (the named backend directory that is never read becomes every directory a backend adapter keeps for itself); 0011's open question of how a backend registers, which this settles. **Supersedes:** nothing.

## Context

ADR-0011 makes pao's core backend-neutral: a backend is its profile plus a small reader for its transcript, not a change to the core. ADR-0025 puts each backend behind one adapter contract, gathered in one explicit table, and ADR-0033, ADR-0049 and ADR-0069 added optional parts to that contract (start-up questions, the backend's own hosts, the context reader). The rest of what the first backend needed did not go through the contract, though. It was written into the core under that backend's name:

- The node's transcript readers and transcript locators were maps in the daemon that named the first backend.
- A new agent's file could only be drafted on a template of that backend, checked by comparing the backend's name, with the transcript placed by that backend's own path function. The UI did the same filtering by the same name.
- A one-off's transcript was removed only at that backend's session directory (ADR-0037 point 3).
- The gate hook command read and wrote that backend's hook wire format directly.
- The reader for that backend's subscription budget (ADR-0035) sat in the budget package, and its name was a configuration constant.
- The file reader hid that backend's settings directory by name (ADR-0052 point 3).

Each of these is a place where a second backend would have to change the core. This ADR states the invariant that keeps that from happening again, and moves each of these parts behind the contract.

## Decision

1. **Only an adapter's package and the table of adapters name a backend.** Outside an adapter's own package, one piece of built code imports an adapter or names a backend: the table of adapters this build contains. Everywhere else, a backend is the name a profile gives, and anything about it is reached through the table. No other built code gives a backend's name, its transcript format or its account readers' names as a literal, and the UI does not either: what the UI shows of a backend comes from the node. Tests are not built into pao, so they may use a backend as a fixture. A test walks the built code and the UI source to hold this invariant.

2. **Everything a backend brings is a part of its adapter, reached through the table.** An adapter starts its backend (ADR-0025) and may answer its start-up questions (ADR-0033) and name its own hosts (ADR-0049). It may also have any of the following parts:
   - its transcript: the format a profile names, the reader for it, and where the backend writes the transcripts of sessions started in a working directory;
   - its context reader (ADR-0069);
   - its hook format: reading the call the backend gives the gate hook, and writing the answer the backend obeys;
   - its account readers (ADR-0035), each by the name an account's `reader` gives, and whether that reader needs a credentials file;
   - the directories the backend keeps for itself inside a working directory.

   The table gathers each part across its adapters. An adapter without a part simply does not offer it. A template whose backend has no transcript part cannot be drafted on. An account reader no adapter has is refused at load, as before.

3. **The gate hook is told its backend.** The node starts each agent with a hook command that names the agent's backend, and the hook reads and answers in that backend's format. A hook command that names no backend comes from an agent still running a hook installed by an earlier build. It speaks the format of the one backend in this build that has a hook. If the build has several backends with a hook, or the named backend has none, the hook fails. The backend's hook wrapper turns that failure into a blocked call, so the hook fails closed (ADR-0004).

4. **A new agent's file is drafted on a template whose backend's adapter can tell where transcripts go.** The new agent's transcript is put where that adapter says. The template list tells the UI which templates qualify, so the UI offers only those and never filters by a backend's name.

5. **What a person can never read from a working directory is `.git` and every directory any adapter keeps** (amending ADR-0052 point 3). This holds whatever backend the agent runs on, because a working directory may have been another backend's. With one backend, this is the same set as before.

6. **A one-off's transcript is removed only at a path its working directory decides.** That is a path inside the working directory, or the place where some backend in this build writes the sessions started there (ADR-0037 point 3). With one backend, this is the same check as before.

## What this ADR deliberately does NOT decide

A second backend and its adapter. Named profiles and any layer above templates. The mirror's convention for a transcript directory, where the live transcript is the newest `.jsonl` file in it: it names no backend and stays as it is, and a backend whose layout differs brings what it needs with its adapter. How a backend's budget windows map onto a figure beyond the shape ADR-0035 already gives.

## Consequences

Adding a backend means adding one package and one entry in the table. Nothing in the daemon, the hook command, the configuration, the budget, the file reader or the UI changes, and the invariant test fails if any of them starts naming a backend again.

With the one backend this build has, behaviour is unchanged except in three visible ways:
- the hook command line carries the agent's backend;
- the draft errors describe a template that cannot be drafted on, instead of naming a product;
- the template list gains a field saying whether a template can be drafted on.

Agents started by an earlier build keep their unnamed hook and are still gated (point 3). The cost is a few optional interfaces on the adapter contract, and a test that reads the source tree.
