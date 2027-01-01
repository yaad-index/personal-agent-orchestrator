# ADR 0138: node-root may manage the proxied MCP servers

**Status:** Implemented

**Builds on:** 0137 (two tags manage the node itself; node-root holds the keys), 0053 (a proxied MCP server whose credential is a secret pao holds), 0102 (an upstream's credential may be a refresh token pao renews), 0037 (a secret leaves nothing in the harness's record), 0049 (credential injection and the egress proxy), 0100 (a per-agent upstream), 0103 (an upstream whose forms pao answers), 0101 (a per-agent server shown to a person). **Amends:**
- 0137: adds one surface, `mcp_upstreams`, to the node-root tier.
- 0053 point 1: "Only the operator binds a secret to a server" no longer holds whole. A node-root agent may bind, to a **URL** upstream, a credential the operator has marked bindable (point 3), and may move such a binding to a new endpoint under point 4. Choosing which secrets and variables may be bound at all, and every binding of a command upstream, stay the operator's.
- 0102 point 1: unchanged in substance, restated here so the line is clear. An upstream with an OAuth 2.0 credential stays the operator's alone, entry and binding both (point 5).

It does not amend 0100 or 0103: the marks those ADRs give the operator stay the operator's (point 6).

**Supersedes:** nothing.

## Context

The MCP servers pao proxies for its agents are configured in `mcp_upstreams` (ADR-0053). Each has a name and either a URL or a command. A URL upstream may carry one of three credentials: a bearer token read from the daemon environment variable named by `credential_env`, one of the node's secrets named by `secret` (which is that server's alone and reaches no task), or an OAuth 2.0 credential (`oauth`, ADR-0102). A command upstream is a separate local process pao starts and talks to over its standard input and output. It inherits only PATH, HOME and LANG from pao's environment, plus its secret in the variable `secret_env` names.

ADR-0137 gave node-admin the node's configuration and node-root its keys (secrets, access grants, the gate's rules). It left `mcp_upstreams` with the operator: it is neither a node-admin nor a node-root tool today. ADR-0053 point 1 and ADR-0102 point 1 both reserve binding a credential to a server to the operator.

The operator wants a node-root agent to be able to install and manage a proxied MCP server, so the fleet's tool surface can be maintained from chat like the rest of the node.

## Decision

1. **node-root may create, edit and remove a URL upstream in `mcp_upstreams`,** through gated tools, each its own act at the node-administration gate. Each is checked and applied exactly as the other node-management tools are: validated before write, a bad change refused whole, the gate shown the whole change. It is **node-root**, not node-admin, because a proxied server carries a credential, which is a key in the sense ADR-0137 reserves to node-root. Points 5 to 7 list the entries and fields this does not reach.

2. **An agent binds a credential; it never sets one.** A node-root agent sets a URL upstream's credential **binding**: the name of an existing node secret (`secret`) or of a daemon environment variable (`credential_env`). It never sets a secret's **value**, which stays set by the operator out of band. A value set by an agent would pass through its transcript, against ADR-0037 and ADR-0137 point 6.

3. **Only a credential the operator marked bindable may be bound.** Without this, `credential_env` could name any variable in pao's environment and `secret` any secret, and a new entry pointed at an endpoint the agent controls would make pao present it there (ADR-0053 point 2).
   - A secret may be bound by an agent only if the operator has marked it bindable to MCP servers. `credential_env` may name only a variable the operator has listed as bindable to MCP servers. Setting or clearing either mark is the operator's alone; node-root's right under ADR-0137 to change secret entries does not include it.
   - ADR-0053 point 1 still holds: a bound secret is that server's alone. The tool refuses to bind a secret that a task may name (including a secret a tag carries for its tasks, ADR-0109) or that another server already holds.

4. **Changing where an entry points is re-gated, with everything that follows the name.** A server's tools are named `<name>__<tool>`, and the access grants (ADR-0053 point 4) and the gate's standing rules are keyed on those names. So a new URL under an old name carries to the new endpoint every grant and rule the operator made for the old one, whether or not the entry has a credential: agents' tool arguments go to the new host, and its results come back as that server's output.
   - Every edit that changes an entry's URL shows the gate the old URL, the new URL, and the grants and standing rules that will now reach the new endpoint. If the entry has a binding, or the edit adds one, the gate shows that binding and its `header` as well.
   - Removing an entry and creating one with the same name is treated the same way. The create shows the gate the URL the name last pointed to, the new URL, and the grants and rules still keyed on that name.
   - An edit that changes the URL without restating the binding in the same act drops the binding. So moving an existing binding to a new endpoint is allowed, within point 3, only as one act the gate sees whole. Removing an entry removes its binding with it.

5. **An OAuth upstream stays the operator's.** node-root may not create, edit or remove an entry that has an `oauth` credential, may not add one to an entry, and may not turn an OAuth entry into one with another credential. ADR-0102's binding and its authorization at the operator's command line (point 4 there) are unchanged.

6. **The per-agent, view and forms marks stay the operator's.** ADR-0100 point 6 lets an uncredentialed per-agent upstream rely on loopback on a host no agent runs on, an assurance only the operator can give, since pao cannot check a host's tenancy. ADR-0103 point 1 has the operator mark an upstream whose forms pao answers. ADR-0101 lets the operator ask a `view` server for a link to an agent's session. So node-root may not set or clear `per_agent`, `view` or `forms` on any entry. An entry that carries any of them stays the operator's as a whole: node-root may not edit or remove it, or replace it under the same name, because a new URL or a changed credential would remove the ground the operator's mark stood on. node-root may set `header` and `tools` on the URL entries it manages, each shown at the gate.

7. **A command upstream stays the operator's for now.** A command upstream makes pao start a program of the configuration's choosing, as pao's user, with the secret in its environment. That is code execution as pao, not just configuration, and it is the sharpest point here. Until the operator decides otherwise (see below), node-root may not create, edit or remove a command entry. It also may not turn a command entry into a URL one, or a URL entry into a command one, and may not replace a command entry with another of the same name. Point 1's removal right covers URL entries only, so an operator-made command upstream can be neither deleted nor overwritten by an agent.

8. **Every change is gated, logged with its maker, and reversible as the other node acts are** (ADR-0137 points 2 and 7). Removing or repointing a server that agents are using takes effect as a configuration change does. A change that needs a restart to take hold says so, and the separate restart act applies it.

## What this ADR deliberately does NOT decide

- **Whether node-root may manage a command upstream** (a program pao starts), or whether command upstreams stay operator-only. This is the operator's call, with the code-execution weight in view. *The recommendation is to allow it at node-root, with the gate showing the full command and arguments and the `secret_env` binding, consistent with node-root already being "trusted as the operator". It is still the sharpest choice and the operator's to make.*
- Whether OAuth upstreams, or the per-agent, view and forms marks, should later be delegated in part.
- Where the bindable marks of point 3 live in the configuration, and the tool names and API shape (as in 0137, the build's).
- Setting a secret's value, which stays with the operator (ADR-0137 point 6).

## Consequences

A node-root agent can stand up, repoint or remove a proxied URL server from chat, so the fleet's tool surface is maintainable like the rest of the node. The credential stays a binding to something the operator chose to make bindable, never a value an agent writes, and neither a credential nor the grants and rules keyed on a server's name reach a new endpoint without the gate seeing that move. The cost is one more sensitive surface under node-root, bounded by the same gate, log and operator-trust footing as the rest of that tier. The genuinely new risks, a command upstream running code as pao and an OAuth credential acting as an account, and the per-agent and forms marks that rest on the operator's own assurances, stay with the operator until they decide otherwise.
