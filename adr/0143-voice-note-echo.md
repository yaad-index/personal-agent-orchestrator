# ADR 0143: Optional echo of voice notes

**Status:** Implemented

Amends ADR-0066 point 4. Addresses #1025.

**Amended-by:** ADR-0151 points 1 and 2 (the echo's mark is `(pao): ` in parentheses, which no channel escapes, in place of `[pao]: `; the echo is not a notice, so it carries no level)

## Context

A sender may want to check what the agent heard. Repeating speech as text
also makes it visible to everyone in a group.

## Decision

Apply the same channel ownership check as for text before fetching a voice
note. No separate grant is needed. Record a non-owner's refusal with its
reason without answering outside the channel's scope. Without a speech
endpoint, refuse the recording as before.

Keep one opt-in switch with the node's transcription endpoint. With
`speech.echo: true`, after successful delivery the communication layer
replies in the same chat with `[pao]: Heard: <transcript>`, using
`(nothing could be made out)` for empty speech. Only voice notes get
this reply. Keep the recording path and caption out of it. A transcription
failure always tells the sender why and delivers nothing, even a caption.

## Consequences

The default keeps transcripts out of chat. Enabling echo affects every
channel on the node, including groups, across all providers.
