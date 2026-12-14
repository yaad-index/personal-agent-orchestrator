# ADR 0101: The operator may ask for a short link to an agent's browser view, sent to them alone

**Status:** Proposed (2026-12-14)

**Builds on:** 0100 (a per-agent upstream, and point 8, its operator surface), 0026 (operator commands from chat), 0052 (a command's file goes to its caller alone), 0012 (access), 0022 (operator subjects). **Amends:**
- 0100 point 8. It said the operator surface is gated by an operator secret, with the agent's identity in the path as the selector. A person now reaches it by a short-lived link that pao asks for on the operator's behalf. The link is the whole capability and selects the session itself. The agent's identity does not appear in it.
- 0026 point 5, for one kind of answer. That point sends a command's answer to the sender on the channel it came from, and in a group channel that channel is the group. A *private* answer goes to the sender's private conversation instead.

**Supersedes:** nothing.

## Context

A per-agent browser server (ADR-0100) keeps one real browser for each agent. A person sometimes has to look at that browser, or act in it: to pass a site's human check the agent cannot, or to see what the agent sees. The server can show a browser's screen through a link that shows that one browser and no other.

How the link reaches the operator is the problem. Agents share the operator's network, so whoever holds a link can open it, an agent included. A link posted in a group channel, or anywhere an agent reads, can be used by an agent until it expires. A link that lasts for days, handed over by hand, stays dangerous for all those days.

The operator already talks to pao from chat (ADR-0026), and a command's answer is meant to reach only its sender (point 5). In a group channel, though, an answer is posted to the group. Only a file goes to the sender privately (ADR-0052).

## Decision

1. **A server marked `view` shows each agent's session, and pao asks it for a link.** At most one per-agent server on a node is marked `view`, which marks only a per-agent server. pao asks it for a fresh link to one agent's session, with pao's credential for that server and the agent's handle, as it asks the server to retire an agent (ADR-0100 point 5). The server answers the whole link and when it expires:
   - the link's address is the server's to know, and is not in pao's configuration;
   - the server decides how long the link lasts, and it is short: minutes, not days;
   - pao keeps no copy of the link.

2. **`/pao browser <agent>` is the operator's command, for an agent the operator may address.** It is for a subject routed as the operator (ADR-0026 point 3). The agent must be on this node and must be one the operator may route to under the access matrix. It must also have a handle, meaning it has used a per-agent server. Asking makes no handle.
   - Every case with no link to give gets the same refusal: an unknown agent, one out of reach, one with no browser, or a node with no `view` server.
   - A server that failed says so, and says nothing about the link.
   - Each request gives a new link. The operator asks again when the last one expires.

3. **The link goes to the sender alone, privately.** The answer is a *private* answer: it goes to the sender's private conversation with pao, also when the command was typed in a group.
   - In a group, nothing is said except a failure to reach the sender, and that failure carries none of the answer.
   - The answer is never fanned out, never mirrored, and never recorded by pao.
   - A platform that would preview a link is told not to, so the platform fetches nothing.
   - A button press for it is answered the same way, in the presser's private conversation.
   - On the node's own local client the answer is the local answer, as for any command.

   A link is safe only where no agent reads. The operator's private conversation with pao is the one place pao keeps from every agent.

4. **It adds no power that pao lacks, and the link's holder is whoever it reaches.** pao's credential for the server already drives every agent's browser, so asking for a link adds nothing pao could not do. The link gives a person what pao has, for one agent's browser, until it expires. A stolen operator chat account can now ask for one, as it can already address that agent. That is why the link is:
   - short-lived;
   - for one agent;
   - for an agent the operator may already address;
   - sent only to the asker.

   It is also why minting a link is not administration in ADR-0026 point 4's sense: a link reaches a browser, not pao.

5. **Removing an agent ends its links.** The server drops an agent's links with the rest of its state when pao retires the agent (ADR-0100 point 5).

## What this ADR deliberately does NOT decide

- Links for an agent on another node of a mesh.
- A link chosen by length, or named for the person it is for, from chat. The server's own operator tooling covers those.
- An action for it on the web surface, or a node command-line subcommand.
- The token format, the view's protocol and how a server enforces expiry, which are the server's own.

## Consequences

The operator gets a browser's screen from chat in one step, when needed, and the link stops working minutes later. No long-lived link sits in a chat history or a bookmark. An agent never sees a link pao gives, because pao gives it only in the operator's private conversation, which no agent reads.

The private answer is a second shape of command answer, beside the file of ADR-0052. Any later command whose answer must not reach a group can use it.

The cost: the link is a bearer capability while it lasts. Anyone the operator forwards it to, or anyone reading the operator's private conversation on the platform, can open that browser until it expires. The protection rests on the link being short-lived and on the operator's private conversation staying private.
