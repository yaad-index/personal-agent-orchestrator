# ADR 0103: The operator answers an upstream's confirmation form

**Status:** Proposed (2026-12-15)

**Builds on:** 0024 (pao as the MCP proxy), 0053 (a proxied MCP server whose credential is a secret pao holds), 0102 (a refresh token pao renews), 0004 (the approval gate), 0049 (the scrub on the way back), 0012 (default-deny). **Amends:**
- 0102's list of what it does not decide: an upstream's form requests to the operator during a call are decided here, for one kind of form. Other kinds stay undecided.

**Supersedes:** nothing.

## Context

Some upstream servers stop a tool call that has an effect beyond the account pao acts as, such as inviting people from outside it or deleting something others share, and ask for a person's confirmation first. MCP calls this elicitation: the server sends the client a form, a message and the fields it wants, and the client answers it. A server may require a client to say it can answer forms, and refuse such a call outright when it doesn't. Its toolset without those calls may also lack tools, such as delete.

Since protocol version 2026-07-28 such a form comes back as the tool call's own answer: the call returns "input required" with the form and an opaque state, and the client repeats the same call with the answer and the state. Before that version, a server sent the form as a separate request on the connection while the call was still open.

pao is the MCP client to its upstreams (ADR-0024). Today it says it can answer no form, so such a call is refused at the server. The person to answer is the operator: the form asks for a human's consent to an effect on the operator's account, and the agent that made the call is the one whose action is being confirmed.

The form a server sends offers its own set of answers. Besides allowing or refusing this one call, it may offer to allow such calls from now on, a standing rule kept at the provider where pao's policy can't see or change it.

## Decision

1. **An upstream may be set to answer forms, and is not by default.** In pao's configuration the operator marks an upstream as one whose forms pao answers, and names, from that server's form, the answer that allows this one call and the answer that refuses it. Only for such an upstream does pao tell the server it can answer forms. For any other, it says it can't, as now.

2. **pao answers only a form it can tie to the call that caused it.** That is a form that comes back as a call's own answer. A form the server sends as a request of its own is declined: on a connection that serves many agents (ADR-0053 point 2), pao can't tell whose call it belongs to.

3. **The operator answers the form, through the gate's ask.** pao puts the form to the operator as a question of the gate's own kind (ADR-0004), on the node that holds the connection, with the gate's question ids. The question names the agent, the server and the tool, and carries the server's message, marked as the server's words.
   - The operator's choices are to allow this call or to refuse it. pao sends the server the answer configured for each (point 1).
   - An answer that would set a standing rule at the provider is never offered and never sent. Standing rules stay in pao's policy, where the operator can see and change them.
   - No answer within the gate's ask timeout refuses the call, as for any other question.

4. **The agent never sees or answers a form.** The form, its message and the operator's answer stay between pao, the operator and the server. The agent gets the call's result, or the server's refusal of it as an error, and nothing else.

5. **A form pao can't answer is declined.** That is a form for an upstream not marked as answering them, a form whose fields aren't one choice holding both configured answers, or a form beyond the third on one call. Declining refuses the call at the server.

6. **pao's own decision on the call comes first and stands on its own.** The gate decides the call before it is sent, as for any upstream tool. A form the server then sends is a second question, put to the operator as point 3 says, never answered from the first decision. An allow before the call says nothing of what the server reveals in its form, such as who would be told.
   - Asking once instead of twice, by not asking pao's question before a call the server always confirms, is not decided here. If decided, it may only drop pao's own question for a tool the server is known to confirm every time, never answer the server's form from pao's decision.

7. **The call waits for the operator.** The call's time limit doesn't run out while the operator's question is open; the ask timeout bounds that wait.

8. **The form is the server's data.** Its message is scrubbed as ADR-0053 point 3 says before it is put to the operator, and is shown as what the server said, not as pao's words.

## What this ADR deliberately does NOT decide

- A form sent as a request of its own, outside a call's answer, even on a connection that serves one agent alone.
- A form that asks for more than a choice of the two configured answers, such as typed text.
- A form that sends the operator to a web page (URL mode), and the server's other requests of the client: model sampling and its roots.
- Asking once instead of twice (point 6).
- Which calls of a given server send a form. That is the server's, and may change with its policy. The operator learns it from the server's own documentation and from the forms that arrive.

## Consequences

An upstream that requires a person's confirmation for some calls can be offered to agents with its full toolset, and each such call is confirmed by the operator, who sees what the server says the call will do.

A confirmed call may ask the operator twice: once by pao's gate before the call, and once with the server's form. That is the cost of keeping pao's decision and the server's apart until it's known which calls the server always confirms.

A call waiting on the operator holds its agent's request open for as long as the ask timeout. The provider keeps no standing rule pao didn't make, so withdrawing an allowance stays a change to pao's policy alone.
