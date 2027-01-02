# ADR 0162: People sign in to their own surface with a code from chat

**Status:** Implemented

**Builds on:** ADR-0005, ADR-0047, ADR-0058 and ADR-0160. **Amends** ADR-0005
point 4 for the user surface only. **Relates to:** #1111 and #1122.

## Context

ADR-0160 gives people their own agents, conversations and tasks, reached
from chat. A person who is away from chat has no way to see them, and the
management UI is the admin's: it is signed into with the operator token and
kept on localhost. A person must never be handed that token, and their
sign-in must never reach an admin route.

People are added by the admin and pao already knows a private chat of each.
That chat can prove who someone is without pao keeping a password.

## Decision

### A second surface, on a listener of its own

- The user surface is a page at `/me` and its API at `/me/api/`, served on
  `ui.user_listen` and nowhere else. Nothing else is served there: no `/v1`
  route, no `/ui`, no `/mcp`, no `/docs`. The admin API, its UI and the
  operator token stay on `listen`, unchanged.
- The `userapi` package is HTTP only: routing, sign-in and request
  translation. Every route calls the same feature the admin API and chat call
  (agentops, streams, answers, catalog, chanconf, the task service and the
  agent lifecycle), with the signed-in person as the caller. No access check
  lives in `userapi`; a feature that refuses is answered with its own status.
- The caller is always the person, never the admin, even when they hold the
  admin flag. ADR-0160 already lists only a named caller's own agents; at
  `/me` the same holds for everything. Admin work is done on the admin
  surface, so a stolen `/me` session never carries admin power.

### Sign-in with a one-time code sent to chat

- A person types their name and asks for a code. pao sends an 8-digit code
  to their own private chat (`comm.Layer.SendPrivate`) and keeps only its
  hash. The code works once, for `ui.user_code_ttl` (10 minutes by default).
  Asking again replaces the code waiting. Five wrong codes end it.
- Only people the admin added can sign in. There are no passwords and no
  sign-up. The reply to asking for a code is the same for any name, whether
  or not it is a person, and whether or not pao can reach them; the reply is
  returned before anything depends on the name (the person is looked up, the
  code made and sent after), so its timing says nothing either. A code that does
  not sign in is answered the same way for a wrong code, an expired one and a
  name that is no one's.
- A code goes only through a channel that says it delivers each message to
  the conversation the layer routes it to alone (`comm.PrivateChannel`, the
  chat services' channels). Any other channel, such as the local channel,
  which shows every message to all who follow it, or a wrapper that does not
  say so, is refused before it is handed the text: the check fails closed. A
  person reached only there cannot sign in by code.
- A session lasts `ui.user_session_ttl` (12 hours by default), is kept in
  memory and ends when pao restarts. Its cookie (`pao_me`) is `HttpOnly` and
  `SameSite=Strict`, and `Secure` behind a proxy or on a TLS request.
  Every API call must carry `X-Pao-UI: 1` and, if it names an Origin, this
  site's, as the admin UI's calls do, so a page on another site cannot act
  with the cookie.
- A person removed by the admin is signed out at their next request. A
  person removed and added again under the same name is someone new: a
  session or code is bound to the person as pao read them when it was made
  (when they were added), and one bound to an earlier person is refused,
  even with no request in between and even if the person is replaced while
  the sign-in is under way. A watch ends with its session: it checks the
  session and the person before each line and, between lines, every second.
  The admin lists people's sessions at `GET /v1/identity/sessions` and ends one
  (`DELETE /v1/identity/sessions/{id}`) or all of a person's
  (`DELETE /v1/identity/subjects/{name}/sessions`).

### Rate limits

Asking for a code is limited to 10 per client address and 3 per name in 15
minutes, whether or not the name is anyone's. Entering a code is limited to
10 per client address in 15 minutes. A failed entry is answered after a
delay.

### Behind a reverse proxy

pao serves plain HTTP on `ui.user_listen`. A nonempty `ui.user_trusted_proxies`
list replaces `ui.user_behind_proxy` so one setting enables Secure cookies and
allows a non-loopback bind (amending ADR-0005 point 4 for this surface alone).
Operators replace the switch manually and terminate TLS at the proxies.

Each entry names an IP or CIDR of immediate peers. Only when the connection's
RemoteAddr matches one may the optional `ui.user_client_header` supply the
rate-limit address. The proxy must set or append the address it saw last.
Otherwise, including a missing or invalid last IP, use the peer. This avoids
relying on a firewall to prevent forged headers. A header without trusted
proxies is a configuration error.

With `ui.user_origins` set, changing calls require one exact listed HTTP(S)
origin (scheme, host and optional port), independent of Host. Reads may omit
Origin. With an empty list, any supplied Origin must match HTTP or HTTPS
plus Host as before. Both modes require the custom header. These settings
apply only to the user listener.

### The first slice

A signed-in person can list their own agents, conversations and tasks; watch
their own agents; answer the approval questions the gate puts to them about
their own agents; and start, stop, restart and launch their own agents from
the profiles and onto the channels their tags and ownership allow. Each is
the feature's existing decision for that person: an agent, task or question
of another person is refused as one that does not exist.

Two feature changes were needed and are made in the feature, not in `userapi`:
the task service lets a person read the tasks they own, as the operator
reads all (a person is not put to the gate, but a deny rule still applies),
and the answers feature lists the gate's questions a caller may answer, the
list the admin API now reads too.

## Consequences

The user surface can be put on the internet, behind a proxy. The admin
surface cannot. A person's chat account is their key: whoever holds it can
sign in as them, as they could already command their agents there.

Anyone can make pao send a person a code, up to the name limit, and can use
up a person's code with wrong guesses. Neither lets them in. The limits keep
both small; the admin can raise nothing here yet. The limit per name counts
every asker, so someone who knows a person's name can use up its three codes
and keep that person from asking for one for up to 15 minutes, each request
replacing the code they were sent. Counting the limit per address and name
instead would let many addresses fill the person's chat with codes; keeping
their chat quiet is chosen over that lockout.

A person whose only private conversation is the local channel, such as a
node owner with no chat, cannot sign in at `/me`. They use the admin UI.

The admin flag does nothing at `/me`: an admin's approval questions for the
node are answered on the admin surface.

## Not decided here

File upload (#1104), killing and collecting an agent, and the rest of the
user feature set come later through the same features. Remembering sessions
across a restart is not done.
