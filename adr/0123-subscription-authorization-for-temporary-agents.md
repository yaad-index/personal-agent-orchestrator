# ADR 0123: Keep concurrent temporary agents off a shared Codex login

**Status:** Superseded by ADR-0127

**Superseded-by:** [0127](0127-trusted-operator-agents-reuse-one-native-login.md). ADR-0127 lifts this ADR's no-go for a shared native login and its release-acceptance gates, so a trusted operator's own trusted agents of any kind may reuse one native login on their subscription, the reduced isolation accepted. It keeps the hard rules this ADR set that are not isolation trade-offs: never switch billing on a subscription failure and never fall back to paid API usage; pao parses or holds no credential and keeps it out of its records; only the named owner selects the shared login, the adapter refuses to replace an existing private login, and private logins stay the default; revocable per-owner consent in force; and provider-terms compliance in its own right.

**Builds on:** 0004, 0033, 0077, 0111, 0122. **Relates to:** 0121 (Proposed), #596, #597, #598, #608, #609.

## Context

One local owner wants concurrent disposable Codex agents on a ChatGPT
subscription, with at most one interactive sign-in per rolling 30 days
of normal operation. Agents must edit source, run tests unattended and
remain accessible through tmux. Separately billed API usage cannot
satisfy this requirement.

## Decision

**No-go for concurrent temporary agents sharing one native login file.**
Keep this mode disabled. Do not start production implementation or a
live concurrency trial on that basis. Preserve existing configured
agents, explicit API profiles and other backends. Never switch billing
modes on a subscription failure.

The operator accepts an explicit warning about local credential visibility
for trusted coding work. That resolves the local risk decision only.
It cannot establish provider support for concurrent use. Reconsider
the decision through a successor ADR if authoritative guidance covers
the proposed topology or a supported alternative meets the baseline.

## Provider evidence

[Codex authentication](https://developers.openai.com/codex/auth/)
supports ChatGPT sign-in. [Plan guidance](https://help.openai.com/en/articles/11369540-using-codex-with-your-chatgpt-plan)
includes Plus and Pro. Entitlement depends on the selected account,
workspace, model and limits. A successful turn establishes access for
that request only.

[Non-interactive mode](https://developers.openai.com/codex/noninteractive/)
describes reuse of saved CLI authentication. The advanced guide for
[maintaining Codex account auth in CI/CD](https://learn.chatgpt.com/docs/auth/ci-cd-auth)
limits that workflow to trusted settings, excludes public and open-source
repositories and explicitly directs concurrent jobs away from sharing
one auth.json. It describes native renewal without guaranteeing a
minimum session lifetime.

That guide addresses CI/CD. It does not settle every local TUI use case.
We found no documented exception for multiple local app-servers reading
the same file with only one allowed to renew. The tested read-only
mount still shares the file. This is a conservative support decision
under the operator's requirements, not a finding of a terms violation.

## Technical evidence

- [Native refresh](../docs/design/runtime-tests.md#native-refresh-inspection-596)
  showed login reuse and atomic replacement. A single-file mount kept
  the old inode. Two synthetic writers raced to exchange one grant.
- [Shared-server isolation](../docs/design/runtime-tests.md#shared-server-isolation-598)
  failed for files and conversations. Separate servers, sockets, homes
  and workspaces blocked the tested peer reads.
- [Terminal recovery](../docs/design/runtime-tests.md#native-terminal-over-a-local-app-server-socket-598)
  preserved native attachment and exact-thread resume. The fixture
  observed codex-tui attribution. pao must not impersonate a client.
- [Worker replacement](../docs/design/runtime-tests.md#native-login-and-worker-replacement-608)
  verified an unattended source edit and unit test. Whole-home reuse
  exposed the old thread. Fresh homes prevented history reuse. The
  shell could open the synthetic login and a socket client could read
  it. Neither tested shell setting restricted filesystem reads.
- [Confined renewal](../docs/design/runtime-tests.md#one-native-writer-with-confined-readers-609)
  produced one synthetic exchange in each of three simultaneous expiry
  trials. Only the writer could reach auth.openai.com. Both roles could
  reach chatgpt.com through encrypted tunnels without bearer injection.
  The reader resumed its thread on a new mount and completed a new
  turn. The interrupted turn was not replayed. A host allowlist cannot
  separate two operations on the same host. Actual workspace routing,
  writer handover and the 30-day target remain unverified.

## Alternatives

- One serialized worker loses concurrency. Independently enrolling each
  worker during setup exceeds the sign-in budget. Neither is an implicit
  fallback. Never clone grants, share a writable login or pool accounts.
- A [registered application](https://developers.openai.com/siwc/token-sharing-open-source/codex-app-server)
  would use its own identity, consent flow, local token storage and
  renewal. The [Sign in with ChatGPT terms](https://openai.com/policies/sign-in-with-chatgpt-terms/)
  govern that integration, including authorization for background work
  and restrictions on sharing. The operator declined this route.
  [Shell snapshots](../docs/design/runtime-tests.md#shell-snapshot-inspection-598)
  also contained synthetic access tokens under default settings.
- Proxy injection succeeded with fixtures. It requires pao to handle
  credentials and cannot establish authorization. Do not introduce a
  central token service or general-purpose API forwarding.

## Consequences

Keep #599–#604, #610 and #611 on hold for this design. Synthetic
investigation of stronger isolation can continue under #620. Any
successor must address the following requirements before release.

1. **Owner and consent.** Before opt-in, warn that shell commands,
   dependencies, build scripts and socket clients may read the native
   login and use the owner's account. Restrict use to trusted local
   work. Record revocable consent by owner, workspace and background
   scope. Verify identity through scheduling, delegation, retries and
   adoption. Reject other users, ambiguous triggers and mesh forwarding.
   Stop active access and dispatch on withdrawal. Leave native sign-in,
   renewal and logout to Codex. Keep secrets out of pao logs, status,
   launch records and harvested output.
2. **Useful isolated workers.** Preserve per-agent writable workspaces,
   fresh histories, private sockets, managed hooks, ADR 0033 settings
   restrictions and the ADR 0122 adapter contract. Exercise actual edits
   and tests, native tmux attachment and separate rollouts. Verify the
   gate before delivery and adoption. Never inherit a predecessor's
   files or permissions. Teardown must preserve operator login state.
3. **Recovery.** Require demonstrably supported routing and exclusive
   renewal ownership. Fence the old writer before any handover. Pause
   dispatch on stale credentials, policy loss or uncertain ownership.
   Reconcile interrupted turns without blind replay. Verify exact thread
   identity and authenticated recovery after replacement, daemon restart,
   crashes, idle expiry and revocation. Honor plan limits and never
   purchase credits automatically.
4. **Acceptance.** Obtain provider evidence and operator approval before
   implementation. Simulate expiry first. Then, with explicit live-test
   authorization, exercise concurrent workers and respawn for at least
   31 days of normal operation. Count required interactive sign-ins,
   including setup across all homes, per owner and subscription. A second
   sign-in in any rolling 30 days fails acceptance. Record redacted
   timestamps, causes and outcomes, separating explicit logout and
   revocation. Missing evidence blocks release.
