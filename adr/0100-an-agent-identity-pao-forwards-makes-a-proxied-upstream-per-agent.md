# ADR 0100: An identity pao forwards makes a proxied upstream per-agent, with nothing provisioned per agent

**Status:** Proposed (2026-12-13)

**Builds on:** 0024 (pao proxies upstream MCP servers), 0053 (a proxied MCP with a secret), 0044 (a tag is the capability primitive), 0012 (tag-scoped access), 0065 (profile/agent/tag), 0049 (credential injection at the proxy), 0097 and 0099 (a confined agent, the fence the forwarded identity rests on). **Amends:** 0024 point 6 (pao calls upstream as itself and the upstream cannot attribute a call to an agent). That holds for a stateless or shared upstream and stays the default. For an upstream explicitly marked per-agent, this ADR has pao additionally forward a stable per-agent identity, while pao still holds the one credential and still makes the per-agent authorization.

## Context

ADR-0024 makes pao a proxy in front of upstream MCP servers: pao holds one upstream credential, calls the upstream as itself, and the upstream sees only pao and cannot tell pao's agents apart (point 6). For a stateless or shared upstream that is exactly right, one credential, the matrix decides per agent inside pao.

A **per-agent-stateful** upstream breaks on it. A per-agent browser MCP gives each agent its own real browser: its own profile, cookies, and a bot-check clearance that must persist for that agent and not leak to another. Under ADR-0024 as written, the only way for such an upstream to keep one agent's session apart from another's is to give each agent a distinct upstream credential and wire each one into pao, minting an identity per agent per such MCP.

That approach is what this ADR exists to avoid. The requirement is that enabling a per-agent-stateful MCP costs one tag, and the per-agent identity is one pao already holds and reuses for every such upstream, not something provisioned per agent. Minting and wiring a credential per agent does not scale and pushes identity management onto whoever adds an agent, when pao already knows which agent is calling.

## Decision

1. **An upstream MCP may be marked per-agent in pao's configuration.** For an upstream so marked, pao keys the upstream's per-agent state by an identity pao supplies, not by a per-agent credential. A single tag grants the upstream's tools (ADR-0044, ADR-0024 points 3 to 5); adding that tag to an agent is the only per-agent operator action; nothing is provisioned per agent, on the upstream or in pao's secrets.

2. **pao forwards a stable automatic per-agent identity to a per-agent upstream, and only to such an upstream.** The identity is one pao already holds for the agent (its identity in the access matrix), surfaced to the upstream as a stable handle carried on the proxied call. pao still calls the upstream as itself with the one upstream credential (ADR-0024 point 1, ADR-0053); the forwarded identity is an attribute of the call, never a second credential. This is the amendment to ADR-0024 point 6: for a per-agent upstream pao *does* attribute the call to an agent. For every other upstream the default is unchanged, pao forwards no identity.

3. **The identity is pao's assertion, derived from the authenticated agent, never the agent's input.** pao sets the forwarded identity from the agent whose grants authorized the call, after authorization, on the pao-to-upstream leg the agent never touches. An agent cannot name itself as another, cannot set, override or strip the identity, and a value arriving from the agent is ignored. This is what lets the fence hold for an `auto` or `skip` agent (ADR-0097, ADR-0099): the identity is not reachable by the agent's own actions.

4. **The forwarded identity is a stable, opaque, safe handle.** It is stable per agent (the same agent reaches the same session across calls and restarts) and constrained to a strict charset and length, because a per-agent upstream uses it as a name on disk and as a URL segment. pao forwards only a handle meeting that constraint; an agent identity that cannot be expressed as a safe handle is refused, never coerced into one (resolve-or-deny, the spirit of ADR-0063 point 4). The upstream independently validates the handle it receives and refuses anything outside the charset/length it allows.

5. **The one shared secret is pao's alone, and a per-agent upstream must be reachable only from pao.** Because the upstream now acts on an identity pao asserts under the single shared secret, whoever presents that secret can act as any agent on that upstream. So the upstream credential is held only by pao and never handed to an agent (consistent with ADR-0024 point 2 and ADR-0049), and an upstream that honours a forwarded identity must restrict its endpoint to pao rather than exposing it on the network. An upstream that cannot be so restricted must not be marked per-agent.

6. **The tag and the matrix are unchanged; only the upstream's keying of state changes.** A per-agent upstream's tools are matrix resources exactly as ADR-0024 points 3 to 5 and ADR-0044 define them, granted by the one tag. The forwarded identity changes only how the *upstream* separates one agent's state from another's; it does not change pao's own per-agent authorization, which remains the thing that decides whether a call is made at all (ADR-0024 Consequences).

7. **An operator surface onto a per-agent upstream selects a cell by agent identity and is gated by an operator secret, not by the agent's.** A per-agent upstream has no per-agent credential and so no caller allow-list; a human surface it offers (for the browser MCP, the noVNC view) therefore addresses a cell by the agent's identity. Who may open a given agent's surface is an operator-authenticated decision: the upstream gates the surface by an operator secret, and treats the agent identity in the surface's path as a selector of which cell to show, never as the thing that authorizes showing it.

## What this ADR deliberately does NOT decide

The wire form of the forwarded identity (the header or field name, and the exact derivation of the handle from the agent) settles in code against ADR-0053's transport. Which upstreams are per-agent beyond the configuration mark (a per-upstream operator choice). The browser MCP's own implementation of points 4 to 7 (reading the identity, validating the handle, locking its endpoint to pao, gating its view), which is the build that follows. The gate's risk mapping of a per-agent upstream's tools (ADR-0004 policy). How pao stores the per-upstream per-agent mark and the single credential (ADR-0005 management surface, ADR-0053).

## Consequences

Adding an agent to a per-agent-stateful MCP becomes one action, adding the tag; no per-agent credential, no per-agent wiring, and the identity is automatic and reused for every such upstream, which is exactly what the operator asked for and what makes the browser MCP usable across the fleet without per-agent setup.

The cost is a sharper version of ADR-0024's single-credential risk. The upstream now acts on an identity pao asserts under the one shared secret, so that secret can act as *any* agent on that upstream, and a flaw in pao's per-agent decision now lets one agent be addressed with another's state, not only reach another's tools. The mitigations are in the decision: the identity is pao's and never the agent's (point 3), the secret and the endpoint are locked to pao (point 5), and the handle is validated on both sides (point 4). The amendment to ADR-0024 point 6 is deliberately narrow: it applies only to an upstream explicitly marked per-agent, and the default (pao as itself, no forwarded identity) is unchanged for every other upstream.
