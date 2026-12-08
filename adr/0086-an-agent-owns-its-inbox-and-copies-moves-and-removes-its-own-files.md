# ADR 0086: An agent owns its inbox, and copies, moves and removes its own files

**Status:** Proposed (2026-12-08)

**Builds on:** 0066, 0080, 0085. **Amends:** 0085 (what an agent owns is its working directory and its own inbox, and the file operations allowed unasked on it include copying, moving and removing a file). **Supersedes:** nothing.

## Context

ADR-0085 let an agent read and write the files of its working directory unasked. Media sent to it is kept in its inbox, in pao's state and outside the working directory (ADR-0066), so that nothing lands in a tree that may be committed (ADR-0080 point 4). Keeping a file is the agent's call (ADR-0080 point 5).

The agent couldn't make that call. Reading the inbox was allowed, but `Read` gives text, and a photo or a document is not text. Copying one into the working directory takes `cp`, a shell command, and every shell command is put to the operator. So the agent asked the person who had just sent the file to copy it by hand.

The inbox is also where other kinds of incoming messages will land. It is the agent's incoming surface, not only a place for media.

## Decision

1. **An agent owns its working directory and its own inbox.**
   - The inbox is the agent's own directory of pao's inbox. It stays where ADR-0066 puts it, outside the working directory.
   - It is a second owned directory, beside the working directory, under the same rules (ADR-0085 points 2 and 3): resolved through every link, compared on a path boundary, one name per existing file, nothing in `.git`, the backend's own directory or pao's places.
   - The inbox is inside pao's state, as a temporary agent's working directory is, and is the agent's own all the same. The rest of the state stays gated, and so does every other agent's inbox.

2. **Every file operation on an agent's own files is unasked.** That covers reading, writing, copying, moving and removing one.
   - Reading and writing are the backend's file tools, as in ADR-0085.
   - Copying, moving and removing are pao's own tools, `copy_file`, `move_file` and `remove_file`, offered to every agent but the governor over pao's MCP surface. They take absolute paths, and work on any content.
   - A deny rule, an ask rule and a task's refused standing still come first.
   - A shell command is not covered. Copying with `cp` is still asked, even within the agent's own files.

3. **pao's file tools touch nothing but the agent's own files.**
   - A path that isn't one of them is refused, never put to the operator. The agent's shell is the way out of its own files, and that is asked as before.
   - pao does each operation itself, through the directory the file is in, opened so that nothing it does reaches past that directory, whatever a link in it says by the time it acts.
   - A copy or a move never takes the place of a file already there. A copy keeps the file's mode.
   - Each tool works on one file. Missing directories on the way to a new file are made.

4. **The inbox is swept as before, however the agent sorts it.**
   - Its retention (ADR-0066 point 2) reaches files in directories the agent made in it, and a directory left empty goes. A link in it is never followed.

## Consequences

- An agent keeps an attachment by copying or moving it into its working directory, unasked. Nothing is written into the working directory unless the agent does it.
- The agent can clear and sort its inbox itself.
- Other kinds of incoming messages, when they come, land in the same inbox and need nothing new from this decision.
- A file can go from the inbox into a tree that is committed, by the agent's own choice. ADR-0080 point 4 only ever stopped pao from doing that, never the agent.
- The check against links is made when pao acts, in the directory itself, so a link swapped in after the gate decided can't take the operation outside it. A swap that makes the operation land in `.git` or a pao place inside that directory takes a process of the agent's, which takes a shell command, and that is gated.
