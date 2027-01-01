# ADR 0151: pao's mark in chat, with a notice's level

**Status:** Implemented

**Amends:** ADR-0143 (the echo's mark) and ADR-0148 (how a notice is shown in chat). **Addresses:** #1052.

## Context

pao marks its own messages in chat as `[pao]: `, and the voice-note echo of
ADR-0143 is written `[pao]: Heard: <transcript>`. Some channels treat square
brackets as markup. Discord escapes them, so the mark shows backslashes.
The default `notify_label`, `[automated-notification]`, has the same problem.

ADR-0148 gives every notice a level and keeps chat to the levels a person
wants to see. In chat, though, a notice looks the same as any other message
from pao, so a warn or an error does not stand out.

## Decision

1. **pao's mark is `(pao): `.** It uses parentheses instead of square
   brackets, so no channel escapes it. This includes the voice-note echo,
   which becomes `(pao): Heard: <transcript>`.

2. **A notice carries its level in a bold `(pao)(level)` mark.** A notice
   at info, warn or error starts `(pao)(info): `, `(pao)(warn): ` or
   `(pao)(error): `, and the mark `(pao)(level)` is bold. Each channel
   makes it bold with its own formatting, and a client whose output is
   not a terminal shows it plain.
   A message that is not a notice, such as a permission ask, an answer to
   a command or the voice-note echo, carries no level and nothing bold, so
   the level marks exactly the notices.

3. **The default `notify_label` becomes `(automated-notification)`.** An
   explicit `notify_label` is kept as written.

## Consequences

- No channel shows escape characters in pao's mark or in the default label.
- A person can see at a glance which messages are notices and how much
  each one matters.
- Each channel adapter renders the bold mark. A channel that streams
  messages to a client, like the local channel, passes the notice's level
  so that the client can render the mark.
- A node that set `notify_label` keeps its label, brackets included.
