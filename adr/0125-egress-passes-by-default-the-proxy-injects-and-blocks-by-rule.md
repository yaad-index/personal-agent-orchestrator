# ADR 0125: Egress passes by default; the proxy injects credentials and blocks only by rule

**Status:** Proposed

**Builds on:** [0049](0049-credential-injection-connectivity.md), [0104](0104-a-confined-agents-shell-runs-and-reaches-the-hosts-its-tags-name.md), [0099](0099-an-agent-is-confined-as-its-own-host-uid-via-subuid-mapping.md), [0012](0012-multiple-humans-access.md), [0037](0037-secret-leaves-no-transcript.md), [0111](0111-a-claude-subscription-authenticates-with-a-long-lived-token-injected-at-paos-proxy.md).
**Amends (on Accept):** 0049 (replaces point 4's three classes with the ordered block / inject / pass-default below, and point 6's reachable hosts), 0104 (removes point 6's ask-once; its ssh points stand).

## Context

ADR 0049 made egress **default-deny** over HTTPS: inject a credential for the hosts a secret's configuration names, pass a profile's own hosts such as the backend API, and otherwise 403; the plane fronts HTTPS only. ADR 0104 added tag-named ssh and asks once, with a 30-minute allow, only for a CONNECT to port 22 on a host no tag names.

For an agent doing real work this is too tight. A reviewer or contributor builds, runs tests, searches for solutions and downloads dependencies across many ecosystems; under default-deny each new resource is a config change or a prompt, so a confined reviewer could not fetch Go modules at all (the proxy refused `proxy.golang.org`), and node, Python, apt and every next ecosystem would each need its own allowance forever. It is every agent, not only dev ones — a helper agent may need web search, file downloads and media. The safety that matters is the **small blast radius** the confinement already provides — own host uid and namespaces (0099), a mount namespace masking pao's state store and other runs' sockets (0049), and a scoped workspace — not the outbound allowlist.

One thing the allowlist did cover: a confined agent **holds real credentials** — the backend login reaches it in direct mode (0111), and non-injectable secrets arrive as values (0109) — so opening egress opens a path to exfiltrate them. This ADR accepts and names that residual, and records its clean removal as a future decision rather than taking it now.

## Decision

Invert the default for HTTP and HTTPS. The egress proxy **passes HTTP and HTTPS to any host by default** (CONNECT for TLS, plain HTTP forwarding), keeping three things over that default, applied in this order:

1. **Block (wins over everything).** Explicit rules refuse a connection by its **resolved destination address at connect time** — after DNS and after every redirect hop, never the hostname in the request, so a name that resolves into a blocked range (DNS rebinding) is still refused. The default block is the node-inward set: loopback (`127.0.0.0/8`, `::1`), RFC1918, CGNAT (`100.64.0.0/10`), link-local including `169.254.169.254` (cloud metadata) and `fe80::/10`, ULA (`fc00::/7`), IPv4-mapped IPv6 forms, the proxy and bridge themselves, and the node's own addresses; plus the node's LAN taken from configuration (an operator-set CIDR list), not guessed from interfaces. A confined agent therefore cannot use open egress to reach the node's loopback, its private network or its internal services.
2. **Inject list** (unchanged from 0049). For the hosts a secret's own configuration names, the proxy fills the real credential from the agent's placeholder at the boundary, never logging it, scrubbing a filled value echoed back on the return leg, and never for a task-named host (0037 point 1).
3. **Pass (default).** Every other HTTP/HTTPS connection passes untouched, with no credential added. A profile's own hosts (0015) no longer need a named class; they pass like any other.

**Default-pass is a byte tunnel, and it excludes port 22.** A CONNECT carries bytes both ways; it does not constrain the protocol or prove the traffic is HTTPS, and it carries no credential — only the inject list adds one. But the node's ssh signing socket signs for `Host *` and is gated only by the proxy's destination check, so if default-pass opened a port-22 CONNECT to an untagged host, a run with signing access could authenticate there with the node's key over a tunnel that itself carries no proxy-added credential. **Port 22 is therefore not part of default-pass**: a CONNECT to port 22 stays gated to the tag-named hosts of 0104 (points 5 and 7). Default-pass covers the other ports.

**Acceptance criterion for the node's ssh key.** A run with ssh signing access can authenticate with the key to a tag-named host and **cannot** authenticate to an untagged host, even where other transport is permitted. The destination scope must be enforced on signing (the agent socket / the gated CONNECT to port 22), not only on the HTTP/HTTPS tunnel.

Pass-through is **audited**: pao logs, per agent and per run, the host and port each connection reached — the one remaining record of outbound activity. There is **no content caching**.

**Accepted residual (this ADR).** A confined agent holds real credentials (0111 direct-mode backend token; 0109 non-injectable secret values), so under default-pass a compromised run — or one prompt-injected through content it reads, such as a pull request, a message or a web page — can send those to any non-blocked host. This is accepted as the cost of the open model on a personal node whose blast radius is small and whose agents are the operator's own.

**Future decision (logged, not taken here).** Move the injectable credentials onto the proxy-inject path so an agent holds only placeholders (0049). This removes direct disclosure of those credential **values** — the agent never holds them — but not all exfiltration: an agent can still use an injected credential to fetch data and send that data to any non-blocked host (0049 point 6), and non-injectable secrets delivered as values (0109) are not covered and need their own delivery strategy. It is deferred because injecting the backend subscription token requires the proxy to TLS-terminate that connection — the client interception 0111 deliberately avoided to not risk the subscription — and that trade needs its own decision.

Everything else in 0049 stands: the network-namespace boundary and single bridge to the proxy so a client ignoring proxy settings fails closed, the masked state store and dangerous host sockets, the per-run name-constrained proxy CA, and the secret-run rules (no memory, no round-trip). Where an unprivileged user namespace is unavailable the driver still declares it cannot enforce (0025 point 4).

## Consequences

An agent fetches whatever its job needs over HTTP/HTTPS — packages for any language, web search, file and media downloads — with no per-host or per-language configuration and no gate prompt on an outbound connection. Safety rests on the blast radius and the block: a compromised agent cannot reach the node's loopback, private network or internal services (the block matches the resolved IP, so a rebinding name does not slip through), cannot read another run's socket or pao's state, and sees only its own workspace. The named residual is credential exfiltration, accepted above; the logged future decision removes direct disclosure of injectable credential values, not all exfiltration, and non-injectable secrets (0109) stay exposed until they get their own delivery strategy. The audit log is the record of what was reached. The block list, with its node-inward defaults, is the only egress configuration that remains, expected to change rarely.
