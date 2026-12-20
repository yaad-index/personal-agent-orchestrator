# ADR 0102: An upstream's credential may be a refresh token pao renews

**Status:** Implemented, amended by ADR-0103

**Builds on:** 0053 (a proxied MCP server whose credential is a secret pao holds), 0037 (secrets and where they live), 0024 (pao as the MCP proxy), 0049 (the scrub on the way back), 0012 (default-deny). **Amends:**
- 0053 point 1: an upstream reached over HTTP may name an OAuth 2.0 credential instead of a single secret. The binding stays the operator's.
- 0053 point 2: for such a credential, what pao presents is an access token it gets with the refresh token, renewed before it expires, not a value read once per connection.
- 0053 point 3: the scrub covers every value of the credential, and every access token pao has presented that has not expired.
- 0053's list of what it does not decide: OAuth flows are decided here for one case, a credential that is pao's own. A server that needs each user's own login stays undecided.

**Supersedes:** nothing.

## Context

ADR-0053 lets an upstream server's credential be one secret pao holds and presents as it is. That covers a server that takes a long-lived key. Some servers take only an OAuth 2.0 access token, and the provider makes each one valid for an hour or so. A token pasted into a secret stops working within the hour, and nothing renews it.

OAuth 2.0 renews a token with a refresh token. The operator grants access once in a browser, as the account the server should act as. The provider then gives a refresh token, which a client exchanges at the provider's token endpoint, with its client id and secret, for a fresh access token whenever it needs one. The refresh token is long-lived but can be revoked by the account's owner.

The account in this case is one the operator sets up for pao, not each user's own. One connection serves every agent granted the server's tools, as ADR-0053 point 2 says. ADR-0053 left OAuth flows undecided because a per-user login doesn't fit that. A credential that is pao's own fits it.

## Decision

1. **An upstream reached over HTTP may name an OAuth 2.0 credential.** In pao's configuration it names, in place of ADR-0053's single secret:
   - the provider's authorization endpoint and token endpoint, and the scopes to ask for;
   - the client id;
   - the client secret, as one of the node's secrets (ADR-0037);
   - the refresh token, as one of the node's secrets held in a file, since pao writes it (points 3 and 4).

   Only the operator binds such a credential to a server, and its secrets are that server's alone, as ADR-0053 point 1 says of a single secret. A local server pao starts as a process cannot name one: it gets its credential in its environment, as before.

2. **pao presents an access token it renews itself.** When pao calls the server and holds no access token, or one about to expire, it asks the token endpoint for a fresh one with the refresh token, the client id and the client secret. It keeps the access token in its own memory only, and puts it as `Authorization: Bearer <token>` on its own requests to the server's configured origin and nowhere else, as ADR-0053 point 2 says.
   - The client secret and the refresh token go only to the token endpoint, never to the server or anywhere else.
   - A refusal at the token endpoint fails the call with an error that names the server and says its authorization must be renewed (point 4), and names no value. pao doesn't retry it in a loop.
   - An access token is not written to disk or to a log.

3. **A refresh token the provider replaces is written back.** Where the token endpoint returns a new refresh token with the access token, pao writes it to the refresh token's file in place of the old one, readable by pao's user alone, before using the access token. A write that fails is reported to the operator and fails the call, since the old token may no longer work.

4. **The operator authorizes once, from pao's command line.** `pao upstream authorize <server>` starts the provider's authorization-code flow with PKCE and a random state:
   - It prints the consent link, asking for the configured scopes and for offline access, so that the provider gives a refresh token. The operator opens it in a browser of their own and signs in as the account the server should act as.
   - The provider sends the browser to a loopback redirect address. pao needn't listen there: the operator pastes the address the browser lands on, and pao takes the code from it. A state that doesn't match is refused.
   - pao exchanges the code at the token endpoint and writes the refresh token to its file, as point 3 says. It never prints the token.

   Authorizing is the operator's, at the operator's own command line. No agent can start it, and no channel carries the link or the code. Authorizing again replaces the refresh token; revoking access at the provider ends it, and calls then fail as point 2 says.

5. **The scrub covers the credential.** ADR-0053 point 3's scrub replaces, in everything a server sends back, the client secret, the refresh token, and every access token pao has presented to that server that has not expired. An expired token is no longer a credential, and keeping every one would make the scrub grow without end.

6. **Everything else in ADR-0053 holds.** Granting the server's tools grants the tools, never the credential (point 4). Using them is not a run that resolved a secret (point 5). What the server sends back is its data, passed on as such (point 6). The gate decides each call as for any other upstream tool.

## What this ADR deliberately does NOT decide

- A server that needs each user's own login, or a credential per agent.
- Finding the endpoints from the server, through the MCP authorization spec's discovery or dynamic client registration. The operator names them.
- Grants other than the authorization code with a refresh token, such as the device flow or client credentials.
- How the operator is told that a refresh token was refused, beyond the failed call.
- An upstream's interactive requests to the operator during a call (MCP elicitation).

## Consequences

An upstream that takes only short-lived OAuth tokens can be offered to agents, under one account the operator sets up for pao, with no token pasted again each hour. The operator authorizes once in a browser and can end it at the provider at any time.

pao now writes one of its secrets, the refresh token's file, where before it only read them. The file is pao's alone, and only the token endpoint's answer or the operator's authorization changes it.

Whoever holds the refresh token and the client secret can act as that account within the granted scopes until the owner revokes access. They are kept as any node secret is, and the scopes asked for are the operator's choice. Ask only for what the server's tools need.
