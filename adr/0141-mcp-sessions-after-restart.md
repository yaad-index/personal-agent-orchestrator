# ADR 0141: The client reopens MCP after a pao restart

**Status:** Implemented

Builds on ADR-0051 point 3 and ADR-0120. Addresses #554.

## Context

A binary upgrade can leave the harness running while replacing the process
serving its tools. The adopted agent keeps its bearer token. That lets pao
identify the caller on the next request. The old MCP session also held the
negotiated protocol version, client capabilities and a stream for notifications.
The new process has none of that state.

## Decision

pao will not revive an old MCP session or silently substitute a new one.
An authenticated request for a lost session gets HTTP 404. The
[MCP transport specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#session-management)
requires the client to send a new initialize request without a session ID
after that response. It can use the same bearer token and keep its conversation.
Only the harness can initiate that exchange on its side of the connection.

Accepting an arbitrary missing ID would also accept IDs deliberately retired
when a subject was forgotten. Saving the ID and its owner would still leave
the peers without a live notification stream. Serving calls statelessly would
give up the way pao tells a running client that its available tools changed.
A separate long-lived intermediary could own the client connection, but would
need its own upgrade lifecycle and a policy for interrupted calls. We decline
that extra service. In particular, pao cannot safely replay a tool call whose
effect may have happened before its response was lost.

## Consequences

A client that reconnects can list and call tools immediately after initialization.
The stale mark clears when pao successfully serves the agent again. A client
that never reinitializes mid-conversation stays cut off until the agent is
restarted. pao leaves that choice to the operator because restarting costs
the conversation. Use in-place reload for configuration changes and plan
binary upgrades around active conversations.

The restart tests in `internal/daemon/stale_test.go` cover rejection of the
old ID, reuse of the token on a fresh session and clearing the stale mark.
