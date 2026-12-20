# ADR 0085: An agent owns the files of its working directory

**Status:** Implemented, amended by ADR-0086

**Builds on:** 0004, 0006, 0046, 0052, 0065. **Amends:** 0004 (the gate allows, unasked, an agent's read or write of a file it owns in its working directory, ahead of the risk levels it allows). **Supersedes:** nothing.

## Context

The gate allows reads unasked and asks about everything else. So every file an agent wrote in its own working directory went to the operator, one question per write. An agent that has to wait for a person before each file of its own task can't do the task.

An agent's working directory is its own: a temporary agent's is made for it (ADR-0006 point 2), and a configured agent's is what its file names. Writing there is the agent using what it owns. What pao has to guard is what leaves that directory.

## Decision

1. **An agent reads and writes the files of its own working directory unasked.**
   - Covered: a file tool call that names one file, `Read`, `Write`, `Edit`, `MultiEdit` or `NotebookEdit`, on a file the agent owns.
   - It is allowed as `workdir`, whatever risk levels the gate allows.
   - It comes after a deny rule, an ask rule, and a task's standing authorization that no longer holds, each of which keeps its place.
   - It comes before the rules' risk levels, the judge and the operator.
   - A shell command is not covered, even one that only touches the directory: a shell reaches anywhere, and stays decided command by command. A command run through pao is not covered either.

2. **A file is the agent's when it really is inside the agent's working directory.**
   - The path must be absolute.
   - It is resolved through every symbolic link before it is compared: the existing part of it, from the deepest part that exists, with the part not yet there put back. The working directory is resolved the same way.
   - It must be below the working directory on a path boundary. A sibling sharing its prefix is outside, and so is `..` out or a link out.
   - An existing file must be a regular file with one name: a second hard link may be a file outside under another name.
   - An agent the node doesn't run, a working directory that isn't absolute, or a path that can't be resolved owns nothing.

3. **Some places inside stay gated, because writing there reaches past the directory.**
   - **The backend's own directories** (`.claude`), anywhere in the path. The backend loads its project settings from there, and those can change the agent's hooks, and so its gate.
   - **`.git`**, whose hooks run on the next git command.
   - **pao's own places**, where a working directory holds them: its state, its configuration's directory, the profiles, agents and recipes directories, the skills sources, secret files, the mesh file and key. An agent editing its own agent file could raise its own tags, and the state holds tokens and grants.
   - A working directory that is inside one of these, as a temporary agent's is inside pao's state, is still the agent's own. One that is such a place, or holds it, doesn't own what is in it.

## Consequences

- An agent works on its own task without a question per file, and the operator is asked only about what leaves the directory.
- A configured agent owns everything its working directory holds. One whose directory is broad, a home directory say, owns its dotfiles too. It should be given a directory of its own.
- The agent's identity is the one its hook sends, set by pao when it starts the session. Standing authorization already relies on it. The settings that could change it are among the places that stay gated.
- The check is made when the gate decides. A process of the agent's that swaps a directory for a link between the decision and the write could reach outside. Starting such a process takes a shell command, which is gated.
