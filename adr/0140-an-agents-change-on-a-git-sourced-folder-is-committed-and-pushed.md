# ADR 0140: An agent's change on a git-sourced folder is committed and pushed for it

**Status:** Proposed

**Builds on:** 0137 (node-admin and node-root tags manage the node itself; every act goes to the gate, and each surface has one writer that refuses before it writes), 0135 (a git-sourced configuration folder syncs, validates before it moves, and rolls back by hand), 0133 (one configuration folder of text files). **Amends:**
- 0137 point 9: settles its open choice. An agent's configuration act on a git-sourced folder is no longer refused; once allowed and written it is committed for the agent and pushed. The matching entry under 0137's "What this ADR deliberately does NOT decide" is settled by this ADR.
- 0135 point 1: "pao does not create, push to or own the repository" no longer holds whole. pao still creates and owns nothing, but it commits an agent's change and pushes it to the branch's remote (point 1), and `pao config sync` pushes commits made in the folder (point 4). A change the operator makes through the UI or chat still shows up as an ordinary uncommitted change the operator commits.
- 0135 point 2: sync no longer refuses a branch that is only ahead of the remote; it pushes it (point 4). A branch that has diverged is still refused.

**Supersedes:** nothing.

## Context

0137 point 9 refused every agent configuration act on a git-sourced folder, as an interim: such a write leaves the working tree with an uncommitted tracked change, `pao config sync` refuses a dirty tree (0135 point 2), and so one agent change would silently block the next sync. The consequence is that on a node whose configuration lives in git, the node-admin write tools are granted but inert, while the point of 0137 is to let an agent the operator talks to manage the node from chat. 0137 left three choices open: commit for the agent, refuse, or allow only on a folder that is not git-sourced. This ADR takes the first: edit locally, then synchronise.

## Decision

1. **An allowed write on a git-sourced folder is committed, then pushed.** The write goes through the gate (0137 point 2) and the one writer for its surface (0137 point 8) exactly as before. Only once it is allowed and written does pao commit the files it wrote, as one commit per git working tree that names the act, the agent that asked and how it was let through, and push that commit to the remote of the branch checked out (its configured remote, else `origin`), to the branch it tracks there (its configured upstream branch, else one of the same name). `pao config sync` fetches and pushes the same branch. The working tree is left clean, so the dirty-tree refusal of 0135 point 2 is never tripped by an agent's write. A folder not in git is written as before, with no commit.
2. **The working tree's own setup is used.** The branch, the remote, the git identity and the push credential are the ones already configured for the folder. Only where the tree has no identity configured does the commit fall back to the name `pao`, so a commit never fails after its write for want of a name.
3. **What cannot be committed cleanly is refused before the gate.** The act is refused, with nothing written, when the folder is pinned to a commit by a rollback (0135 point 5; a commit there would be left behind by the next sync), or when a file the change writes already holds an uncommitted change (the agent's commit would take the operator's edit in with its own). The check runs before the gate and again before the write. It is refused too when a file the change writes lies under a `.git` that git cannot read (no git binary, or git refusing a folder owned by another user without a `safe.directory` entry): such a folder is git-sourced, and passing it as one that is not would skip this check and the commit. Only a file with no `.git` above it is taken as outside git. Only the files the change writes must be clean; other uncommitted changes in the tree are left alone. A file git ignores, or one that was there already but untracked, is written but left out of the commit, so nothing the operator keeps out of the repository is put in it by an agent.
4. **A failed push leaves the change live and committed; sync pushes it.** The write and the commit stand; the agent is told it was committed but not pushed. `pao config sync` then finds the branch only ahead of its remote (with no remote named, the same one the commit was pushed to, so the retry never publishes to another repository), validates the local tip as it would any commit, pushes it, and continues as before. A branch that has both local and remote commits the other lacks is refused, as before, for the operator to reconcile. This keeps 0135's rule that nothing is merged or overwritten.
5. **A failed commit leaves the change live and uncommitted, and the operator is told.** A commit can still fail after the write (a hook refusing it, a lock). The write is not undone, since the change is already in effect; the agent is told, the log records it, and the operator is told that the folder must be committed or discarded before the next sync.
6. **A write and its commit hold the folder against a sync.** From the check before the write to the push, the act holds a lock file in the working tree's git directory. `pao config sync` and `pao config rollback` take the same lock, so one run from the command line waits for an agent's write and commit to finish instead of running git between them, and an agent's write waits for a sync. Other tools that commit in the tree do not take it.
7. **Restart, update and trigger acts are unchanged.** They are not writes to the folder (0137 point 9).

## Consequences

The node-admin write tools work on a git-backed node, and every agent change is a commit in the operator's repository, with its maker and approval in the message, so the repository's history stays the configuration's history (0135). The operator's own edits through the UI or chat keep the 0135 behaviour. Pushing from the node needs the node's credential to have write access to the repository; without it each agent change stays a local commit until a sync with a working credential pushes it.

## Alternatives considered

- **Keep refusing.** Leaves the node-admin write tools inert on every git-backed node, which defeats 0137.
- **Allow only on a folder that is not git-sourced.** The same outcome as refusing for an operator who keeps their configuration in git, and pushes them away from git to use the tools.
- **Commit but never push.** The tree stays clean, but every sync would then be refused for a local commit the remote lacks, so the block 0137 point 9 described would return one step later.
- **Undo the write when its commit fails.** A second write after the first, which can fail in its turn, for a case the operator can settle with one git command once told.
