# ADR 0125: Egress passes by default; the proxy injects credentials and blocks only by rule

**Status:** Proposed

**Builds on:** [0049](0049-credential-injection-connectivity.md), [0104](0104-a-confined-agents-shell-runs-and-reaches-the-hosts-its-tags-name.md), [0099](0099-an-agent-is-confined-as-its-own-host-uid-via-subuid-mapping.md), [0012](0012-multiple-humans-access.md), [0037](0037-secret-leaves-no-transcript.md).
**Amends:** 0049 (replaces its default-deny egress, the "otherwise 403", with default-pass plus a block list), 0104 (drops the ask-once on a host no tag names).

## Context

ADR 0049 made egress **default-deny**: the proxy injects a credential for the hosts a secret's configuration names, passes a profile's own hosts such as the backend API, and returns 403 for anything else; ADR 0104 softened that to asking once, with a 30-minute allow, on a host no tag names. For an agent whose job is real work this fights the orchestrator's purpose. A reviewer or contributor builds, runs tests, searches for solutions and downloads dependencies across many languages and tools; under default-deny each new resource is either a config change or a gate question, so a confined reviewer could not fetch Go modules at all (the proxy refused `proxy.golang.org`), and node, Python, apt and every next ecosystem would each need its own allowance forever. That is the opposite of an agent having what its job needs on a system meant to stay simple.

The safety that matters is the **small blast radius** the confinement already provides, not the outbound allowlist: the agent runs as its own host uid in its own namespaces (0099), its mount namespace masks pao's state store and other runs' sockets (0049), it holds no real credential — only a placeholder filled per-host at the proxy (0049) — and it sees only its own workspace. Open outbound does not enlarge any of that.

## Decision

Invert the default. The egress proxy **passes outbound traffic through untouched by default**, and keeps two lists over that default:

1. **Inject list** (unchanged from 0049). For the hosts a secret's own configuration names, the proxy fills the real credential at the boundary from the agent's placeholder, never logging it, scrubbing a filled value echoed back on the return leg, and never for a task-named host (0037 point 1). A host not on the inject list passes with no credential added. A profile's own hosts (0015) no longer need a named class; they pass like any other.
2. **Block list.** Explicit rules refuse a host or address range, and nothing else is refused. The default block is the node's own private network and internal services — loopback (already masked), the node's LAN and the services running on it — so a confined agent cannot use open outbound to pivot inward. 

Pass-through is **audited**: the proxy logs the host each agent reached, the one record of outbound activity. There is **no caching** of fetched content; the staleness and invalidation it would add outweigh the benefit on a personal node.

Everything else in 0049 stands: the network-namespace boundary and single bridge to the proxy so a client ignoring proxy settings fails closed, the masked state store and dangerous host sockets, the per-run name-constrained proxy CA, the no-task-named-host rule, and the secret-run rules (no memory, no round-trip). Where an unprivileged user namespace is unavailable the driver still declares it cannot enforce (0025 point 4). Only 0049's default-deny of unknown hosts and 0104's ask-once are replaced.

## Consequences

An agent fetches whatever its job needs — packages for any language, web search, file and media downloads — with no per-host or per-language configuration and no gate question on an outbound connection. Safety rests on the blast radius: a compromised agent still cannot reach the node's private network or internal services, read another run's socket or pao's state, or obtain a real credential (it holds only placeholders filled per-host at the proxy), and it sees only its own workspace; the worst open outbound grants is exfiltration of what that agent's own job already exposes. The audit log is the record of what was reached. A host that must be refused is added to the block list — the only egress configuration that remains, and expected to be rare. The 30-minute host-allow prompt of 0104 is gone, removing a source of operator interruptions on routine work.
