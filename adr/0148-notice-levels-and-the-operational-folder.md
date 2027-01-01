# ADR 0148: Notice levels, with every notice kept in a person's operational folder

**Status:** Implemented

**Builds on:** 0061 (a task change reaches its owner), 0081 (a person is reached on one channel), 0112 and 0116 (a tag carries folder mounts). **Amends:** 0061's delivery to operators, and the notification routing in the channels docs (a person's notification channel shows every notice of pao's); 0112 point 7, where no part of pao's state may be mounted. **Relates to:** #1040, and #1037 (the node log, ADR-0147), which rotates with the same code.

**Amended-by:** ADR-0151 point 2 (in chat a notice starts with a bold `(pao)(level)` mark, which a message that is not a notice does not carry)

## Context

Every notice of pao's (a task picked up, started or done, a comment, a cancel, a reminder, an update) goes to the person's "Notifications and task results" channel. With several agents and triggers that is a steady stream. The operator starts ignoring the channel, and with it the few messages that need them. A chat history is also hard to use later: an agent can't be pointed at it to look for patterns.

## Decision

1. **Every notice has a level: info, warn or error.** pao sets it by the kind of notice:

   | level | notices |
   |---|---|
   | info | task picked up, a status reported, done, a comment, an edit, a cancel, a restart or update that went through, anything else about the node |
   | warn | task blocked, paused or waiting on the person, task taken back or retried, a budget that can't be read, a task notice that couldn't be delivered to its owner agent, a reminder, a trigger paused or made unseen |
   | error | task failed, configuration refused, an update that did not come back, an agent that could not start or whose turn failed |

   A reminder is warn by default because the person asked for it, and its trigger may set another level (`level:` beside `notify:`). Each kind is listed once in code with its level, and the docs list the same, held to it by a test. A new kind of notice is given a level when it is added. A budget nearing or past its limit, and a restart that didn't come back, have no notice today. When one is added, it takes the level the issue gives it: warn for nearing, error for the other two.

   Some of pao's messages aren't notices and keep going to chat as before: permission asks (gate questions and interactive prompts), an answer to something the person did (a command, a stream view), and the message in point 6.

2. **Every person has an operational folder, always.** pao makes `<state_dir>/operational/<user>/` for each person, with no setting needed: when the node starts, and when a person is added. It writes **every** notice for that person there, at every level, so the folder is the complete record. Chat is an extra copy for the levels the person wants to see, never a replacement for the file. A notice is for the people it is routed to (0081): a task's or the node's notice is for each operator, and a notice about an agent is for its user, and for the operators as well when that user is not an operator or the agent has no user (0046 point 4). A notice about an agent whose user is an operator is for that user and not for the other operators, so it is in their folder and not in the other operators'. When pao reaches that user on no channel of theirs and the notice passes their chat level, it is shown on the channels no one owns (0082 point 3), so it is for the node owner too, as below. The channels no one owns, such as the local channel, are the node owner's (0078), so the owner's folder keeps what they would show, even with no channel of the owner's own. pao's messages about an agent that go to its stderr bindings follow the bindings, as before, and aren't written to a folder.

3. **A minimum level for chat.** The person's notification channel gets only the notices at or above their chat level. The default chat level is warn: info lives only in the folder, and warn and error go to chat as well as the folder. Each person may set their own level over the default, for example error to see only failures in chat, or info to see every notice there. An explicit level is kept as set, info included, apart from having set none. Permission asks are not notices and always go to chat. The channels no one owns follow the node owner's chat level, for an operator user's agent notice shown there too: it is shown only when it passes both that user's level and the owner's, and below the owner's it is kept in both folders and shown nowhere, which is its delivery, not a failure. In general a notice that reaches no chat because the chat level of someone it is for held it back, the agent's user's, an operator's or the node owner's, has been filed in their folder, and that is its delivery; a permission ask is never held back, so one that reaches no one is still a failure. The level is set per person in Access → People → Edit, next to the channel choices, and with `pao identity chat-level <user> [<level>]`.

4. **A rotated log, like /var/log.** pao writes `notices.jsonl` and rotates it itself, as logrotate would. When a write would take it past the size limit, it becomes `notices.jsonl.1`, older ones shift up, and the oldest beyond the kept count is deleted. Size and count are node settings with defaults, `logs.max_size_mb` (10) and `logs.keep` (5), so the folder never grows without bound. Rotation is pao's own, with no external logrotate. Every write and rotation holds an exclusive lock on a lock file beside the log, whose inode never moves, and all its state is on disk, so it is safe across restarts and the supervisor handoff. One package does it (`internal/rotate`). The node log (ADR-0147, #1037) rotates with the same package and the same two settings, so both logs behave alike and there is one rotation to maintain.

   Each line is JSON and holds the time, the level, the kind, the task id and title or the trigger name where there is one, the agent, the owner, and the notice text exactly as chat would have shown it, label included.

5. **The folder is an ordinary folder.** It belongs to pao's user and is not readable by agents unless mounted. The operator mounts it on an agent with a tag, read-only, like any other folder (0112, 0116), so an agent can be asked to look into what is there. This amends 0112 point 7: `<state_dir>/operational` and the folders in it are the one part of pao's state a tag may mount, and only read-only. A read-write mount is refused: pao writes the logs and their locks there with its own permissions, and an agent that could replace one with a symlink could steer pao's writes outside the folder. Any other folder that holds or lies in pao's places is still refused. pao gives the folder no other special handling.

6. **A failed write is not lost.** If pao cannot write a notice to a person's folder, it sends that notice to their chat whatever its level. The first time, it also tells them in chat that the folder is failing, with the folder's path and the error, and that every notice comes to chat until it can write again. Once a write works again the chat level holds again, and a later failure is told anew.

## What this ADR deliberately does NOT decide

- Reading the folder from pao's own tools or UI. The folder is for an agent the operator mounts it on, and for the operator's own tools.
- Levels for the messages that go to an agent's stderr bindings: a binding says where an agent's notices go, and it keeps doing so.
- Quiet hours or batching of the notices chat does show.

## Consequences

- Chat keeps to what needs the person by default, losing nothing: the folder has the rest, in a form an agent can read. Notices that went to chat before, a task picked up or done, a comment, now reach chat only for a person who sets their level to info.
- Every notice kind is given its level in one list in the code, and a test holds the docs to that list.
- The folder's size is bounded by `logs.max_size_mb` × (`logs.keep` + 1) per person.
- A tag may now give an agent part of pao's state: the people's notices, and nothing else of it. What is there is what chat would have shown those people.
