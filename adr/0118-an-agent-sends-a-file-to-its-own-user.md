# ADR 0118: An agent sends a file to its own user

**Status:** Implemented

**Builds on:** 0078 (every agent has a user), 0081 (the one channel a person is reached on), 0029 and 0079 (an agent's output bound to a channel), 0087 (an unaddressed message reaches each person once), 0052 (a file sent from a workdir, as a command's answer), 0085 and 0086 (the files an agent owns), 0050 (formatting per channel), 0105 and 0106 (danger levels). **Relates to:** #475.

## Context

An agent cannot send a file to a person. The one outbound file path is `/pao file <agent> <path>` (ADR-0052): a person asks, and the file comes back as the command's answer. ADR-0052 left "an agent sending a file on its own initiative" undecided. An agent that makes a chart, a report or a voice note has no way to hand it over.

Most of what such a send needs already exists:
- Every agent has a user (ADR-0078).
- Every person has one channel they are reached on (ADR-0081, `Reaches`).
- An agent's output already has a routing order (turn origin, a bound channel, standing bindings, else each person once).
- The files an agent owns are defined (ADR-0085, ADR-0086).
- Both chat adapters can upload a document, for the command path.

What is missing is a tool, a rule for where the file goes, and limits.

## Decision

1. **Every agent gets a `send_file` tool**, as it has `copy_file`, with no tag or grant (the governor excepted, as for the file tools). It takes one or more paths and optional text. It is synchronous: it returns where each file went, or why it was refused.

2. **The recipient is always the agent's user** (ADR-0078). The agent never names a recipient. An agent whose user cannot be reached is refused with that reason. Nothing is queued or retried. A task's owner who is not the agent's user is not a recipient.

3. **A file goes to one place: the first of these that applies.**
   - (a) The conversation the current turn came from, when it is on a channel the user owns.
   - (b) The channel the agent is bound to as a whole (ADR-0079).
   - (c) The first standing binding of the agent's output to a channel the user owns, never a log channel.
   - (d) Otherwise the user's own channel (ADR-0081), privately unless the user chose a group there.

   A binding to someone else's or an operator's destination is skipped. A group conversation is used only where the user chose it and everyone who reads it may (as for any output). The file arrives once, in the spirit of ADR-0087.

4. **Only a file the agent owns is sent** (ADR-0085, ADR-0086): in its working directory or its inbox, never `.git`, the backend's own directory or pao's places. It must be a regular file, resolved through links. A missing file and one not owned are refused the same way, with no question.

5. **Text goes with the files.** The optional text is rendered per channel (ADR-0050) and goes as the first file's caption. Past the platform's caption limit, it goes as its own message before the files. Several files go as one message each, up to a configured number per call.

6. **pao decides how a file is shown.** It reads the file's type from its content and name; the agent does not declare it. An image, a voice note, a video or a document is sent with the platform's own kind where the adapter has one; a voice note the platform cannot play goes as a document.

7. **What may be sent and how large is node configuration.** The node configures:
   - a list of allowed types, which by default covers images, common audio and video, text and PDF;
   - a size limit per platform and per kind, never above what the adapter can carry.

   A file refused for its type or size is refused before it is uploaded, and the reason names the limit. The command path of ADR-0052 uses the same limits.

8. **A channel that cannot carry a file says so.** Sending a file becomes an explicit adapter capability. A channel without it is passed over for the next place in point 3. If none can carry the file, the call is refused.

9. **The send is green by default.** It sends the agent's own file to its own user, which is no more than the user can already read with ADR-0052. The operator may place it in a group like any tool (ADR-0106), and ask mode still asks.

10. **The send is recorded** in the agent's history with each file's name, type and size. pao keeps no copy.

## What this ADR deliberately does NOT decide

- Sending to anyone but the agent's user: a task's owner, other people, a group the user did not choose.
- Moving errors and task notices onto the user's channel (raised on #475). Today task notices go to the owner agent's session (ADR-0061).
- Carrying a send across the mesh.
- Albums, archives or directories, voice transcoding, and outbound content scanning.
- The exact config keys and default limits, which are the build's within points 7 and 8.

## Consequences

- An agent can hand its user what it made, on the channel the user is already talking to it in, without knowing the platform.
- The user is the only recipient, so the tool cannot be used to reach anyone else, and only the agent's own files can leave.
- File limits become node configuration shared with the command path, replacing the adapters' hard-coded caps.
- The riskiest rule is point 3's choice of a group conversation; it reuses the existing read check rather than adding a new one.
