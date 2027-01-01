# ADR 0135: A git-sourced configuration folder syncs, validates before it moves, and rolls back by hand

**Status:** Implemented

**Extends** 0133 (the configuration folder) and 0120 (reload). Refs #570, #801.

## Context

Everything an operator hand-edits (node settings, tags, MCP upstreams, skills) is one folder of text (0133). The operator wants it to come from a git repository they maintain, not be edited in place, and wants to get back to an older configuration when a newer one misbehaves. The issue names `paoctl`; pao has one command, `pao`, and the rollback is a `pao config` subcommand.

## Decision

1. **The folder is a git working tree.** The operator clones their repository to where `pao.yaml` lives. pao does not create, push to or own the repository; pao's own writes (0133) show up as ordinary uncommitted changes the operator commits. *(Amended by 0140: an agent's write and pao's own writes to the managed file are committed and pushed by pao.)*
2. **`pao config sync <config>`** fetches the remote, takes the tip of the followed branch, validates it, and fast-forwards the folder to it. It refuses a folder with uncommitted tracked changes and a branch that cannot fast-forward. Nothing is merged or overwritten. *(Amended by 0140 points 4 and 8: uncommitted changes pao made on its own are committed first, a branch only ahead of the remote is pushed, and a diverged branch is rebased onto the remote's tip, validated and pushed; a real conflict, local commits that include a merge, or a result that does not validate is refused, with the folder as it was.)*
3. **Validate before moving.** The candidate commit is checked out into a scratch worktree and given the same check as `pao config check`. A commit that fails is reported and the folder is not touched. Files git does not track (an ignored secret) are not in the scratch tree, so a configuration must validate without them.
4. **Activate by reload.** After the folder moves, sync asks the running node to reload (0120). A refused reload leaves the folder moved and the node on its last good configuration, and says so. `--no-reload` skips the request.
5. **`pao config rollback <ref> <config>`** is the manual rollback: any commit, tag or branch is validated the same way, and the folder is detached at it, then reloaded. It prints the commit it left, so rolling back again undoes it. A pinned folder is not moved by `sync` until `--branch` names the branch to return to.
6. **Not built:** automatic revert after a failed validation or reload, a scheduled sync, and a webhook. Sync is run by the operator, a cron job or an agent.

## Consequences

A bad push cannot reach the node through sync: it is refused before the folder moves. Rollback works with git alone if pao is down; the command only adds validation and the reload. The history of configuration is the repository's, not pao's.
