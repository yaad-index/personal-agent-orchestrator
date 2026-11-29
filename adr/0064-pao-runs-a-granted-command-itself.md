# ADR 0064: pao runs a granted command itself, through an exec tool it owns

**Status:** Proposed (2026-11-29)

**Builds on:** 0063, 0037, 0053, 0049, 0006, 0036, 0024, 0004, 0012. **Amends:** nothing (it settles the execution mechanism ADR-0063 deferred). **Supersedes:** nothing.

## Context

ADR-0063 authorizes command execution by a tag but deferred "the concrete execution mechanism (whether pao gains a command-execution capability bound to the grant, or constrains an existing Bash built-in that itself invokes ssh)". Constraining the Bash built-in cannot be made correct: the pre-tool-call hook (ADR-0004) only allows or denies a call, so it cannot guarantee the agent's shell runs the bytes pao hashed, which is the time-of-check/time-of-use race ADR-0063 point 7 exists to close, and it would leave the host's ssh key in the agent's own environment, against ADR-0037. ADR-0037 and ADR-0053 cover a credential pao holds for its own network calls, but not pao spawning a process on an agent's behalf. So pao runs the granted command itself, through an exec tool it owns, and this ADR fixes that tool.

## Decision

1. **pao exposes an exec tool; the agent asks, pao runs.** An agent calls the exec tool with a command; pao parses and scopes it by ADR-0063 and, if in scope, runs it itself. The agent never runs the granted command and never holds the host credential. The Bash built-in stays parsed-and-scoped by the gate (ADR-0063) but is not the path for a remote command and carries no script "always"; the exec tool is the only path for a command that uses a grant and for the content-hash "always" of ADR-0063 point 7.

2. **pao runs the parsed argv directly, with no shell.** pao executes the resolved argv vector that ADR-0063's parser produced, not a shell string, so there is no second shell to re-split, expand or chain, and the thing run is exactly the thing checked. A command the parser could not fully resolve never reaches here; it was denied at the gate (ADR-0063 point 4).

3. **The bytes run are the bytes checked (ADR-0063 point 7).** For a command that runs a script, pao runs the exact bytes it hashed, holding or streaming them to the interpreter rather than re-reading an agent-writable path at run time, so a content-hash "always" is sound and an edit between check and run cannot take effect. A script whose bytes pao cannot fix before the run, a remote script, is never run under "always"; it is ask or deny (ADR-0063 point 7).

4. **ssh is pao's own connection: pao's pinned config, the key from secrets.** pao runs ssh with a pinned configuration, ignoring the agent's and the login user's ssh config (ADR-0063 point 5b), and with the key resolved from the node's secrets for that run (ADR-0037), put only on pao's own ssh process and never into the agent (ADR-0053's custody shape). The destination is the grant's host and login user after alias resolution (ADR-0063 point 5c).

5. **A pao-run process reaches only what its grant names.** Drawing ADR-0049's default-deny egress onto pao's own spawned processes: a run has no open network beyond its grant, a local command to the local host, an ssh run to the grant's remote host, enforced by namespaces where the host can (ADR-0049 points 3 and 5) and, where a run needs a credential and the host cannot enforce, refused rather than run unconfined (ADR-0049 point 5, ADR-0025 point 4). How this composes with the gate's own call-level decision is left as ADR-0049 left it.

6. **A run is bounded, and a cap is a typed failure.** Every run has caps on output size, wall-clock time, and concurrency; exceeding one terminates the run and returns a typed reason to the agent by class (ADR-0063 point 8, a timeout, an output cap, a concurrency refusal), not a bare failure. The cap values and where they are set are configuration.

7. **A run is tied to its task.** Cancelling or tearing down the task that owns the run (ADR-0036, ADR-0006) cancels the run and kills its process; what the run produced up to that point is still harvested to the owner, so a cancel loses no output (ADR-0006 point 4).

8. **What reaches the agent is the run's output as data.** The agent receives the run's stdout, stderr and exit status, bounded by point 6, delivered as data it reads and never as instructions (ADR-0024, ADR-0008), and scrubbed of any injected value on the return leg (ADR-0049 point 2). pao itself does not act on a run's output.

9. **A run has a defined working directory.** It runs in the owning task-agent's isolated working directory (ADR-0006 point 1), not a path the agent chooses per call.

## What this ADR deliberately does NOT decide

The exact cap values and where configuration holds them (point 6); the precise argv-execution and byte-streaming implementation (points 2 and 3); the pinned ssh configuration's contents and the key-reference resolution detail (point 4, ADR-0037); how the exec tool's egress classes compose with the gate's call-level decision (point 5, as ADR-0049 left open); and cross-node exec, which no accepted ADR provides today (ADR-0013 point 4, ADR-0049).

## Consequences

A granted command runs as pao's own process, with the host credential in pao's custody and the checked bytes being the run bytes, so ADR-0063 point 7 and ADR-0037 both hold where constraining the agent's shell could keep neither. The agent gets only bounded output as data, a run dies with its task and nothing it produced is lost to teardown, and a pao-run process reaches only the host its grant names. The cost is that pao now owns a process executor and its lifecycle, a surface it did not have before, which is why the run is namespaced, capped, task-bound and credential-isolated rather than a bare spawn. This builds on ADR-0063 (the authorization whose execution it settles), ADR-0037 and ADR-0053 (the credential pao holds and never hands the agent), ADR-0049 (the egress plane and its enforcement), ADR-0006 (the task-agent's workdir and harvest-on-teardown), ADR-0036 (the task a run belongs to), ADR-0024 and ADR-0004 and ADR-0012 (output-as-data, the gate, default-deny); it supersedes nothing.
