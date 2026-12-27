# ADR 0138: node-root may manage the proxied MCP servers

**Status:** Proposed

**Builds on:** 0137 (two tags manage the node itself; node-root holds the keys), 0053 (a proxied MCP server whose credential is a secret pao holds), 0037 (a secret leaves nothing in the harness's record), 0049 (credential injection and the egress proxy). **Amends:** 0137, adding one surface to the node-root tier. **Supersedes:** nothing.

## Context

The MCP servers pao proxies for its agents are configured in `mcp_upstreams` (ADR-0053): each has a name, a URL or a local command pao runs, and, where the server needs one, a credential — a bearer token named by `credential_env`, or one of the node's secrets named by `secret`, which is that server's alone and reaches no task. ADR-0137 gave node-admin the node's configuration and node-root its keys (secrets, access grants, the gate's rules), but left `mcp_upstreams` with the operator: it is neither a node-admin nor a node-root tool today.

The operator wants a node-root agent to be able to install and manage a proxied MCP server, so the fleet's tool surface can be maintained from chat like the rest of the node.

## Decision

1. **node-root may create, edit and remove an entry in `mcp_upstreams`,** through gated tools, each its own act at the node-administration gate, checked and applied exactly as the other node-management tools are (validated before write; a bad change refused whole; the gate shown the whole change). It is **node-root**, not node-admin, because a proxied server carries a credential and, for a command server, runs a program as pao — both are keys in the sense ADR-0137 reserves to node-root.

2. **The credential boundary of ADR-0137 point 6 and ADR-0053 holds unchanged.** A node-root agent sets a server's credential **binding** — the name of an existing node secret (`secret`) or the `credential_env` variable name — never a secret's **value**, which stays set by the operator out of band (a value set by an agent would pass through its transcript, against ADR-0037). A server's secret remains that server's alone (0053): the tool may not point a server at a secret in a way that also exposes it to tasks or other servers.

3. **A URL upstream and a command upstream are not the same risk.** A URL upstream is an HTTP endpoint plus an optional credential; node-root manages it as above. A **command** upstream makes pao run a named program, in pao's own process and environment — that is code execution as pao, not merely configuration, and it is the sharpest point here. Which of the following the operator wants is left to them (see below); until decided, a node-root tool may create or edit only a **URL** upstream, and a command upstream stays the operator's.

4. **Every change is gated, logged with its maker, and reversible as the other node acts are** (ADR-0137 points 2 and 7). Removing or repointing a server that agents are using takes effect as a configuration change does; a change that needs a restart to take hold says so and is applied by the separate restart act.

## What this ADR deliberately does NOT decide

- **Whether node-root may set a `command` upstream** (a program pao runs), or whether command upstreams stay operator-only. This is the operator's call, with the code-execution weight in view. *The recommendation is to allow it at node-root with the gate showing the full command and arguments, consistent with node-root already being "trusted as the operator", while noting it is the sharpest choice and remains the operator's to make.*
- The tool names and API shape (as in 0137, the build's).
- Setting a secret's value, which stays with the operator (ADR-0137 point 6).

## Consequences

A node-root agent can stand up, repoint or remove a proxied MCP server from chat, so the fleet's tool surface is maintainable like the rest of the node, while the credential stays a binding the operator's secret backs and never a value an agent writes. The cost is one more sensitive surface under node-root; it is bounded by the same gate, log and operator-trust footing as the rest of that tier, and the one genuinely new risk — a command upstream running code as pao — is held back from agents until the operator decides point 3.
