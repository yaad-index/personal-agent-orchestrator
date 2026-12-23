# ADR 0127: One native Codex login for one operator's configured agents

**Status:** Proposed

**Would supersede:** [0123](0123-subscription-authorization-for-temporary-agents.md) in full.
**Builds on:** 0004, 0033, 0077, 0111, 0122. **Tracks:** #637, #599, #604, #773.

## Context

The operator runs Codex in two local terminals in different folders
with one ChatGPT subscription. PAO should preserve that workflow for
the same person's trusted agents. Sharing authentication does not require
sharing the process that receives prompts, supplies tool credentials or
selects a conversation.

[Codex authentication](https://learn.chatgpt.com/docs/auth) documents
native file storage and warns that login restrictions can sign a user
out. [CI/CD guidance](https://learn.chatgpt.com/docs/auth/ci-cd-auth)
directs concurrent jobs away from sharing a credential file. It describes
runners and does not establish support for this local multi-terminal
arrangement. This decision cannot grant provider permission. Apply the
operator's plan and workspace restrictions. Keep CI jobs, shared services,
other people and machines outside this mode. Record unresolved provider
questions and evidence under #596 before claiming support.

## Decision

1. Allow one local operator to opt their configured agents into the
   service user's native file login. Keep independent logins as the
   default. The operator sets `login_owner` and the matching workspace
   on a named account. Restrict the account to that PAO user. A workspace
   selects an organization or personal workspace and cannot verify which
   person signed in. The operator verifies the account before enabling it.
   Never change the native account to satisfy an agent request.
2. Keep the usual PAO lifecycle. Assign each agent its own home, launch
   one interactive CLI per tmux session and keep its configuration, gate,
   MCP credentials and transcript separate. Use the same gate, grants,
   budget checks and operator-defined schedules as for private configured
   agents. Account selection conveys no tool or task authority. Retain
   native hook review. Restrict this use to the operator's own trusted
   work and destinations. Do not expose the subscription to other users
   through delegation or remote forwarding.
3. Native Codex owns sign-in, storage, renewal and logout. Allow its
   local processes to use the same writable login. This replaces the
   exclusive renewal requirement for this personal login mode.
   Never copy grants, pool accounts, substitute paid API usage or build
   a token service. A login error stops the affected work. Report the
   interruption and check the last completed action before resuming.
   Never blindly replay a turn.
4. To withdraw consent, stop all participating sessions and disable
   their scheduled work before removing the account opt-in. Restart
   the daemon with the new configuration. Refuse adoption across a change
   of login source. Use Codex logout for account-wide withdrawal.
   Removing a link or changing configuration alone cannot revoke tokens
   already loaded by a running process.
5. Build disposable agents on the same personal login model behind the
   existing recipe checks. Keep them disabled until provider evidence,
   scoped consent, managed gate checks and recovery have been verified.
   Restrict background authority to operator-defined work. Recheck owner,
   grants and task identity at dispatch and adoption. Cancel on withdrawal.
   Preserve the native login across teardown while discarding private
   worker state. Verify cancellation, restart, harvest and name reuse.
   Require explicit authorization before live trials. Keep
   explicit API profiles and other backends unchanged. The serialized
   proposal in 0124 remains a separate option under review. Do not enroll
   this login in an exclusive writer scheme.

## Consequences

- Explain exposure before opt-in. A link in each private home points
  to the service user's `~/.codex/auth.json`. The pinned CLI
  [resolves the target before replacement](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/login/src/auth/storage.rs#L367-L385).
  In the [linked login trial](../docs/design/runtime-tests.md#private-native-homes-with-one-synthetic-login-701)
  native renewal replaced the target inode and preserved both links.
  A single-file bind kept the old inode. Reusing the existing login
  requires access to its writable parent for locks and atomic rename.
  A dedicated directory would require a separately placed login.
- The outer Codex process can read and modify the service user's
  settings, history and credentials. Treat hooks, dependencies, commands
  and local tools as trusted. Shell restrictions reduce exposure but
  cannot establish isolation from a process running as the same user.
  Never include credentials in PAO output or records.
- Simultaneous renewal can interrupt one turn even with native commit
  locking. Track recovery under #611. Keep the rolling 30-day limit on
  interactive sign-ins and the 31-day normal-operation trial under #604.
  Test expiry with synthetic credentials first. Require authorization
  and a usage budget before live testing. Record only redacted times,
  outcomes and causes. Separate manual logout and revocation. A second
  required sign-in within 30 days or missing evidence prevents declaring
  parity.
