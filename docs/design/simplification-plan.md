# Simplification plan

Written 2026-12-24 against commit 6a2f5eb, after a five-part audit of the
code (feature inventory, the daemon package, the permission chain, tags and
what an agent instance sees, identity/channels/mesh/inbound surfaces), and
refreshed the same day against 0003ae7 (see "Progress" in section 4). This
page is a plan, not a record of what is built; the operator docs stay the
record, and an ADR governs wherever this page and an ADR differ. Each phase
ends with the ADRs it supersedes and the docs it updates.

The work is tracked on GitHub under the milestone **pao 1.0: a personal
orchestrator**, one issue per phase in the order they are done: #798 (Phase
0), #799 (1), #800 (2), #801 (2b), #802 (3), #803 (4), #804 (5), #805 (6),
#806 (7, alongside), #807 (8). Each milestone issue names the older issues
its phase absorbs, so none is built separately. The audit numbers in
section 2 are as of 6a2f5eb and are kept as the baseline the phases are
measured from; what has since changed is listed under "Progress".

## 1. What pao is for

The owner's goals, which every phase is judged against:

1. **Personal.** One operator who is the admin; other people are users.
   Nothing sized for an enterprise.
2. **Safe from the outside.** No inbound surface an attacker on the network
   can reach; the agent is treated as untrusted input.
3. **Hands-off.** A simple task runs without the operator approving each
   command. Hard outer limits come from the sandbox, not from prompts.
4. **Eventually multi-user.** A user is a known person with external handles
   (a Telegram chat id, a Discord server id, later a task-manager key). A
   channel belongs to one user; an agent belongs to one user; an agent talks
   only to its own user's channels; a user sees only their own agents,
   channels and tasks in the UI; the operator sees everything.
5. **Tags are the capability primitive.** Everything an agent can reach is the
   fold of its tags' bundles, and an instance is told only what that fold
   contains. Persistence, including memory, is a mount a tag carries.
6. **Multi-harness.** pao began Claude Code-only and must run other coding
   agents. Harness specifics live in the adapter; the core, the daemon and
   the permission model never name one.
7. **Configuration is text files in one folder.** Everything the operator
   decides lives there, whether they typed it or the UI wrote it, so the
   folder can be kept in git and handed to an agent to edit. Runtime state
   lives elsewhere and may use whatever store suits it.

Accepted compromises: isolation is a dial. A harness that cannot support a
part of it (Codex is the named case) runs with less, and the docs say so,
rather than being refused.

## 2. What the audit found

Numbers are non-test Go lines at 6a2f5eb. The whole tree is ~73k.

**Enterprise-shaped or unreachable.** The mesh (~2.8k hand-written, 4k
generated, plus grpc/protobuf and a protoc pin in CI) solves multi-machine for
one operator; its stated purpose, failover, was never built. The Codex
"managed worker" path (~585 lines across `lease_linux.go`, `peer_linux.go`,
`checkpoint_linux.go`, `inspection.go`, `worker_config.go`,
`policy_contract_linux.go`) was reachable only from tests (removed in #813). Budget override duplicates priority exemption. Recipe git pull, harvest
curation and `pao config migrate` are one-time or distribution tooling. ADRs
0039-0043 describe a "v2" that was never built; ADR-0075, also unbuilt, is
the one part of it this plan keeps (section 7). The Judge of ADR-0004 is an
interface nobody implements.

**Safety gaps, verified in code.**

| # | Gap | Where |
|---|-----|-------|
| S1 | The default `ask` agent runs unconfined: pao's uid, whole home, open network. Confinement is applied only to task one-offs, `auto`, `skip` or system-policy agents. **Closed by #812.** | `internal/daemon/egress.go` `wrapStart` |
| S2 | An `ask`-mode task one-off gets the network and state masks but not the home view, so it still sees `~/.ssh`, `pao.yaml`, other agents' workdirs. **Closed by #812.** | `wrapStart`, `homeView` guarded by `auto \|\| policy` |
| S3 | Every agent gets `PAO_SECRET_<NAME>` for every file secret on the node and a placeholder variable for every injected secret, whatever its tags. | `internal/daemon/daemon.go` (secrets env), `internal/daemon/egress.go` `rulesFor` |
| S4 | The gate hook identifies its caller from the `PAO_AGENT` environment variable; the gate socket does not authenticate per agent. The MCP side already uses a token. | `cmd/pao/hook.go`, `internal/gate/transport.go` |
| S5 | `~/.claude` and `~/.claude.json` are bound read-write into every `auto`/`skip` agent: the operator's login and every agent's history, shared. A `direct`-mode login token sits in the environment. | `internal/backend/claudecode/parts.go`, `daemon.go` login env |
| S6 | Panes inherit pao's whole process environment except four scrubbed variable classes. | `daemon.go` env scrub |
| S7 | Reads run unasked in every mode with no place fence, so an unconfined agent reads secret files without a prompt. | `internal/gate/gate.go`, `internal/action/reads.go` |
| S8 | A sandboxed agent can reach any public host (fine) but no private one, ever: the proxy blocks every LAN address with no way to open one, so a home server on the LAN is unreachable from the sandbox. The agent's network must be open, not narrowed further. | `internal/egress/outbound.go` `blocked` |

**Structure.** `internal/daemon` is 13.3k lines: about 2.8k of wiring and
10.4k of business logic that landed there; `run()` is 1,114 lines. Three
hand-maintained error tables (`temp.go` `translate`, `meshnode.go` `grpcErr`,
`meshcmd.go` `fromStatus`) have drifted. `internal/channel/local` (4.8k) is
the HTTP management API, not a channel. The injected backend table is
bypassed by 39 calls to the global one.

**Identity.** Nine identity-ish concepts. `access.Subject` knows only
`KindOperator` and `KindAgent`, so a non-operator person cannot act anywhere;
ownership is checked by comparing person-name strings in seven places across
four packages at the baseline. ADR-0128 is Accepted (#788) and both of its
implementation PRs have merged: #796 (a person is a matrix subject, the
owner steers and binds) and #797 (a known person claims an open channel).
Phase 4 builds on them.

**Two mechanisms for one job**, eleven cases. The costly ones: six layers
decide whether an action may run (~9.5k lines, about eleven concepts to
configure "run tests and edit files unasked, no network"); two ways for an
agent to reach another host (tag `ssh` vs the exec tool); three output-routing
mechanisms; seven paths that start an agent; three state-storage idioms.

**Multi-harness.** The adapter contract is small (three required methods,
six optional single-method interfaces) and no production code outside
`internal/backend` names a harness. Vendor shape leaks in by other routes:
`core.BudgetFigure{Week, FiveHour}` encodes one vendor's quota windows, the
confinement plane binds a harness-specific home, and the hook contract is
proven only against Claude Code.

## 3. The target

What pao looks like when the plan is done.

- **Every agent is sandboxed**, in every mode, on a node that can do it. A
  node that cannot refuses to start an agent unless its file says
  `unconfined: true`, and the UI shows a standing banner. Mode decides what
  prompts, never what is fenced.
- **The sandbox is a declaration, never a limit.** It starts empty and tags
  fill it, so any job is possible once a tag names what it needs. An agent
  that maintains pao gets a tag whose `mounts` include the configuration
  folder read-write (section 8), and pao reloads on the change. An agent
  that updates a home-automation server reaches it over the open network,
  or gets a tag with `ssh: [that host]` if it needs a shell there. Today's default agent sees everything
  and is asked about everything; the target agent sees what it was given
  and is asked about nothing green. That is more able to work, not less.
- **Reach is declared on tags only:** `mounts` (including the memory folder),
  `ssh`, `exec`, pao `tools`, `secrets`, `skills`, harness built-in tools,
  inherit categories, `reach` to other agents, `unattended: true`. The
  network is open for every agent, always; only pao's own addresses are
  blocked. A template says how to run a harness; a recipe says
  where the workdir comes from; a task carries tags and a brief. Nothing else
  adds capability.
- **One fold.** `config.Effective(tags)` computes an agent's whole capability
  and every consumer reads it: dispatch, gate, MCP tool offer, egress rules,
  secret materialisation, confinement spec, harness launch, skills. The
  instance's environment, mounts, tool list and token scope derive from the
  same fold, so it knows only what it carries.
- **One classification**, groups with four levels: green, yellow, red,
  never. **Two modes:** `attended` (green runs; yellow and red ask) and
  `unattended` (green and yellow run; red asks and denies on timeout).
  Default `attended`. An operator's "always" adds a component rule to a green
  `trusted` group on the agent or tag, never to a global policy file.
- **Two roles.** One `Person` record per known human with external handles
  and an operator flag. `access.Subject` gains `KindPerson`. Every ownership
  and reach question goes through `access.Allowed`. A person logs in to the
  UI and sees their own agents, channels and tasks; the operator sees all.
  An agent sends only to channels its owner owns.
- **One machine per pao.** No mesh. A second machine is a second pao, and
  the two share work only through the shared task system (section 7).
- **Harness-neutral core.** The adapter contract gains what phases 1 and 6
  need (token-authenticated hook, a per-agent harness state directory,
  isolation categories it can honour), the contract test checks each, and
  both shipped adapters pass it. The Codex adapter keeps its interactive path
  and loses the unreachable worker path.

## 4. Phases

**Progress (2026-12-24, main at 0003ae7).** Phase 0 is done: ADR-0130
merged (#809), superseding 0039-0043, 0004 and 0075 whole and fixing the
status drift. Phase 1: S1 and S2 are built (#812: every agent sandboxed
where the node can, the home view for all of them, `unconfined: true` only
in a configured agent's own file, no node-wide switch); #810 shipped a
stopgap for the hidden-home mount bug that S5 removes again. Phase 2: PR 1
is done (#813, the Codex managed-worker path and ADR-0124 withdrawn) and
so is PR 2 (#814: the mesh, its protobuf, grpc and the protoc CI step are
gone; ADR-0131 "each pao instance runs independently" supersedes 0013,
0017, 0018 and 0054 and is Proposed pending the operator's acceptance).
ADR-0128 parts 1 and 2 merged (#796, #797) ahead of Phase 4. Everything
else below is as planned.

Each phase is independently shippable and leaves the tree green. Sizes are
rough: S under 500 lines changed, M under 2k, L more. Dependencies are listed;
otherwise phases may interleave.

### Phase 0. Decide and record (S, docs only) — done, #809

- One umbrella ADR, "pao is a personal orchestrator", stating section 1's
  goals and superseding 0039, 0040, 0041, 0042, 0043 (unbuilt v2) and
  recording that the Judge of 0004 point 5 is withdrawn. It also records
  the decision in section 7: the mesh is replaced by an external task
  source shared between independent pao instances. Under the all-or-nothing
  supersession rule it supersedes 0075 whole in order to replace point 1,
  carrying points 2 to 6 forward for Phase 8 to build.
- Fix status drift: 0120, 0122, 0125, 0126, 0127 are built; 0034's "this is
  what runs" is stale (the governor is removed by 0048).
- Add this page to `docs/README.md` under "For contributors".
- Name the two accepted trades in the umbrella ADR, in plain words: (a) the
  network is open for every sandboxed agent, so a prompt-injected agent can
  reach any service on the home network that trusts the local network
  (Phase 1 S8; `egress_lan` is the opt-out and ships with an example); (b)
  an agent that legitimately carries a secret can send it over that open
  network (ADR-0125's residual, restated).
- Resolve section 7 point 7 here rather than later: the recommendation is
  that a harness built-in tool may ride a tag, superseding ADR-0075 point 1,
  because in the fold model the owner decides what each bundle carries.
- Rule for the corpus: every superseded ADR gets a `Superseded-by` header
  naming the ADR that now carries the decision, and the two genuinely new
  models, the Phase 5 permission model and the Phase 6 fold, each get a
  short ADR of their own, so no decision lives only in this page.

### Phase 1. Close the safety gaps (M, no new concepts) — S1+S2 done, #812

Small, contained diffs, each with the existing test file beside it. Do these
before any refactor so the refactors move safe code.

| Gap | Change | Files |
|-----|--------|-------|
| S1, S2 | Confine every agent `wrapStart` sees when the node can. Apply `homeView` to every confined agent. Keep the one escape: `unconfined: true` on the agent file, refused for a temporary agent, surfaced as a notice. | `internal/daemon/egress.go`, `internal/config/agents.go`, `internal/notice`, `docs/permissions.md`, `docs/concepts.md` |
| S3 | Emit `PAO_SECRET_*` and injected placeholders only for secrets one of the agent's tags carries; re-sync on tag change (the retag path already exists). | `daemon.go` secrets env closure, `internal/daemon/egress.go` `rulesFor`, `internal/runsecret` |
| S4 | The hook sends `PAO_AGENT_TOKEN`; the gate resolves the agent from the token via the same registry the MCP server uses and ignores the name field. Make this part of the adapter contract: a `Hooker` is given the token's location, not the agent's name. | `cmd/pao/hook.go`, `internal/gate/transport.go`, `internal/gate/gate.go`, `internal/agenttoken`, `internal/backend/backend.go`, both adapters, `internal/backend/contract` test |
| S5 | Give each agent its own harness state directory (history, settings, cache) in place of the shared home. The adapter names what it needs (`HarnessHome(agent) (path, binds)`), the plane places it. **Nobody logs in again:** the account's credential is pao's, configured once per account, and reaches the agent as today (proxy injection, or the token in the environment where the harness needs it). A harness that can only authenticate from its own home files gets the account's login files placed into its directory at launch (ADR-0127's shared native login), which is the sharing the owner accepts. | `internal/backend/backend.go`, `internal/backend/claudecode/parts.go`, `internal/backend/codex/*`, `internal/daemon/egress.go`, `internal/daemon/login.go`, `docs/credentials.md` |
| S6 | Start the tmux server with an explicit allow-listed environment instead of inheriting pao's. | `daemon.go` env scrub, `internal/tmux`, `internal/control` |
| S7 | Follows from S1: inside the sandbox there is nothing to read. Remove the "unconfined agent reads everything" paragraph from `docs/credentials.md` once S1 lands. | docs |
| S8 | Open the network. The proxy stops blocking private ranges; the only addresses it keeps blocking are loopback and the node's own, so an agent cannot reach pao's API or the proxy itself from inside. No allowlist, no tag key, no "no network" mode. The existing optional `egress_lan` stays for anyone who wants to block a range. | `internal/egress/outbound.go`, `docs/permissions.md` |

S5 also hides every other agent's harness directory from each sandbox,
since all agents share one uid until ADR-0099; that is part of S5's done-when
and of its contract case in Phase 7.

Upgrade of a running node: S1 changes runtime behaviour only, and the
rollback is `unconfined: true` on the agents that break; S3 to S6 change
no on-disk format. Each PR says so in its description.

ADRs superseded: 0094 (confinement no longer follows mode), 0097 (default-deny
home becomes universal), 0125 (amended: private ranges pass; only loopback
and node addresses are blocked; the trade is named in the umbrella ADR and
in `docs/permissions.md`, with an `egress_lan` example). Codex: S1 and S5 apply as far as the
adapter can honour them; `docs/codex.md` states what it cannot.

### Phase 2. Remove what does not serve the goals (M, deletion) — PR 1 done #813, PR 2 done #814

In this order, each its own PR:

1. **Codex managed-worker path.** Delete the six files, their ~9k of tests,
   and the `Command` parameters that are always empty. Withdraw ADR-0124.
2. **Mesh.** Delete `internal/mesh`, `proto/`, `scripts/genproto.sh`, the
   protoc CI job, `cmd/pao/mesh.go`, the nine `daemon/mesh*.go` and
   mesh-guarded branches (`if a.cmds == nil` blocks), the `node` field on
   `core.Profile` and composite ids, the UI "Other nodes" page, grpc and
   protobuf from `go.mod`. Supersede 0001 (point about a mesh), 0013, 0017,
   0018 (the cross-node parts), 0054 (keep the UI points). Update
   `docs/concepts.md`, `docs/running.md`, remove `docs/design/mesh-transport.md`.
   The replacement is section 7: machines share work through an external
   task source, not through each other.
3. **Niche legs.** Budget override (ADR-0108; keep priority exemption
   0113); recipe pull (`recipe/pull.go`); harvest curation endpoints
   (`harvest/edit.go`, the PATCH/PUT/DELETE routes, ADR-0095); `pao config
   migrate` and the removed-key refusal shims once the owner's config is
   migrated. Each withdraws its ADR and updates the doc page that described
   it.

   **Kept, after review:** the upstream OAuth refresh leg (ADR-0102) and
   confirmation forms (ADR-0103), because a Google-API upstream such as a
   calendar server stops working within the hour without the refresh leg;
   and per-agent upstream handles (ADR-0100), which is how a browser server
   keeps one browser per agent. The one hard-coded command on top of them,
   `/pao browser` (ADR-0101), is generalized in Phase 6 point 7.

Phase 2.2 removes the drifted `grpcErr`/`fromStatus` tables for free; only
`translate` remains and Phase 3 relocates it.

### Phase 2b. One configuration folder, text only (M)

See section 8 for the layout. Depends on Phase 2 (mesh and its `mesh.yaml`
are gone).

1. Define the split: **configuration** is what the operator decides;
   **state** is what pao learns while running. Move every configuration
   store into the configuration folder as YAML, one file or one directory
   per concern, written by pao with a comment header saying so. Today's
   misfiled ones: `grants.json`, `bindings.json`, `streams.json`,
   `channel-defaults.json`, `policy.json`, `budget-overrides.json`,
   `shared-logins.json`, `managed.yaml`, and the persons and bindings in
   `identity.db`. Everything that belongs to a person (their channels,
   their routing, their "always" answers) lives under `people/<name>/`,
   because a channel is bound to a person, not to the node.
2. No binary store for configuration. Persons and their handles leave
   `identity.db` and become `people/<name>/index.yaml` in the configuration
   folder, with the person's channels and routes beside it. The message window (`messages.db`) and the rejected-inbound
   record (`rejected.db`) are runtime state and keep bbolt.
3. One writer, validate before write. Every UI or chat change goes
   through one `config.Store`, which runs the full configuration check on
   the candidate and **refuses before writing** anything the next start
   would reject; only then is the file written and applied in-process.
   pao never holds configuration that is not on disk and never writes a
   file it would refuse. Three reload paths, kept distinct as ADR-0120 has
   them: pao's own write applies itself; a hand edit or an agent's edit is
   applied by an explicit `pao reload` (or SIGHUP, or the UI button); there
   is **no file watcher**. A refused reload names the file and keeps the
   last good configuration in effect. Acceptance tests include a channel
   edit applied by reload and a rejected edit that leaves the old
   configuration running.
4. One state directory with only runtime records: temps, harvests,
   transcripts, tokens, the task run ledger, the message and rejected
   databases, budget figures. Nothing in it is needed to recreate a node
   from its configuration folder.
5. `pao config check` validates the whole folder; `docs/getting-started.md`
   shows the folder once, with which files are the operator's and which pao
   writes.
6. Upgrade and rollback are deliverables, not a footnote: the first start
   imports the old state files into the folder and **keeps the originals
   untouched** until the operator removes them; a downgrade to the previous
   release reads the originals as before. The import is idempotent and
   logs every file it wrote.

Supersedes the storage points of 0005, 0019, 0020, 0023, 0029, 0056, 0082,
0083, 0087, 0088, 0120 (extended: reload also follows pao's own writes).
Updates `docs/getting-started.md`, `docs/running.md`, `docs/ui.md`,
`docs/channels.md`.

### Phase 3. Split the daemon (L, code motion)

Pure motion with the 27 `run`-calling test files kept green at each step.

1. `run()` becomes a `node` struct built by named phase methods (scrub env;
   open stores; control plane; comm layer; confinement plane; temp manager;
   MCP server; local surface; adopt; serve). The launch closures
   (`WithCommand`, `WithEnv`, `backendReady`, `WithOnStop`) become methods.
2. Move the confinement plane (`egress.go`, `mounts.go`, `login.go`,
   `ssh.go`, `runsecrets.go`, `agenttokens.go`, `shared_login.go`,
   `memory.go`) into `internal/egress` as `egress.Plane` with an options
   struct; it is the most security-sensitive 1.7k lines and deserves a
   package doc. **Before the motion**, land a behaviour test of the plane
   as it is (which agents are confined, what each spec binds and masks,
   which secrets reach which agent), and run the same test after; the move
   is the one step in this phase that needs its own before/after proof.
3. Move the HTTP API adapters (`channelconfig`, `claim`, `defaults`,
   `identityapi`, `grantsapi`, `rejectedapi`, `promptsapi`, `notices`,
   `triggers`, `standingapi`, `streamapi`, `lifecycleapi`, `taskAPI`,
   `node.go`, `caveats`, `recipes`, `skillsview`, `budget`, `backends`) and
   `internal/channel/local` into one `internal/api` package. The local
   channel adapter that remains in `internal/channel/local` is the small
   part that speaks `comm.Channel`.
4. Move transcript following and views (`followers`, `streams.go`,
   `savedstreams.go`, `watch.go`, `render.go`) into `internal/mirror`.
5. Move `exec.go` into `internal/hostexec`, `media.go` into `internal/comm`,
   `skills.go` into `internal/skills`, `files.go`/`owned.go`/`sendfiles.go`
   into `internal/workfile`, the task dispatcher collaborators from
   `tasks.go` into `internal/task`, `profiles.go`/`agentmode.go`/
   `agenttags.go`/`mode.go` into `internal/profilefile`.
6. One `agentops.Locate(name)` (find, access check, same-words refusal)
   replaces three linear registry scans, nine hand-written "no agent"
   errors and five identical `Allowed` calls. Collapse `chatCommands` onto
   `tempAPI`/`streamAPI` so chat, HTTP and MCP share one service per
   operation.
7. Honour the injected backend table: delete the package-level
   `backends.Table()` captures and thread the table through the 39 call
   sites. This is what makes a third harness testable with a fake table.
8. Move `core/egress.go`, `core/compact.go`, `core/account.go` and the
   terminal-pane parts of `core/runtime.go` to the packages that own them;
   replace `BudgetFigure{Week, FiveHour}` with a vendor-neutral set of named
   windows the adapter declares.

Target: `internal/daemon` under 2.5k lines. No ADR changes; `AGENTS.md`'s
package list is updated.

### Phase 4. Two roles (M, enables multi-user)

Depends on Phase 3.3 (one API package) for the UI session work.

1. `access.Subject` gains `KindPerson{Name}`, **taken from #796** rather
   than added again. `identity.Subject` is the one
   person record, `people/<name>/index.yaml`: name, operator flag, one
   handle per provider (`telegram: <chat id>`, `discord: <user id>`), a
   base channel, and attachments such as a task-system token. **The handle
   line in the file is the identity.** No invite and no `/register`: that
   flow (ADR-0020) and the `pao identity` bind subcommands go. A person
   with no handle for a provider cannot use that provider, and a message
   from an unknown sender is recorded and ignored as today. **The claim
   stays, re-scoped to channel creation (ADR-0083):** a known person asks
   for a channel in the UI, gets a one-time token, posts it in the
   conversation, and pao writes the channel under that person with the
   conversation id it learned. Identity was never in question; the claim
   tells pao which conversation and that the person is in it. This is the
   claim as #797 merged it (ADR-0128 point 2); Phase 4 keeps it and only
   narrows who may be the claimant to a person already in `people/`.
   **Dependency, stated:** "the handle is the identity" holds because the
   provider authenticates its sender ids (Telegram and Discord do). A
   provider that cannot authenticate a sender gets no handle type and so
   cannot carry a person.
2. The chat inbound resolves handle to person and builds
   `command.Caller{Subject: access.Person(name)}`; the hard-coded
   `Operator: true` goes. Operator is a flag the matrix reads; it changes
   what a person may see and do, never what a channel is. There is no
   admin channel. If pao later needs an admin event stream, it goes to a
   channel an operator created and chose for it, which is left open here.
   **Channels derive from identity:** a person defines channels only on
   providers they hold a handle for, and each person names one **base
   channel** where their gate questions and notices go (replacing today's
   separate "permission channel").
3. Route every owner check through `access.Allowed`: `comm/scope.go`,
   `daemon/defaults.go`, `daemon/bindings.go`, `task/service.go`
   (`visible`/`assigned`/`admin`), temp spawn's `Loosens`. Channels become
   matrix resources, as 0005/0012 intended. A person owns their channels and
   agents; an agent may send only to its owner's channels (enforced in
   `comm/outroute.go`), which implements the rule ADR-0128 proposed without
   its "claim an open channel" step.
4. UI: per-person login (a person's own token, or a chat-delivered one-time
   code), sessions carry the subject, every list filters by `Allowed`. A
   person creates, launches and stops their own agents from the UI; pao
   writes them under `people/<name>/agents/` (section 8). The operator's
   view is unchanged.
5. Grants shrink to the human side: person to agent/tool by name or tag.
   Agent-to-agent reach moves to tags in Phase 6.
6. Acceptance tests carry the owner-only rule across chat, UI and API: if
   one person owns both an agent and a channel, another person acting as
   operator still cannot bind them or set that default; administrative
   visibility never changes that result (ADR-0128 point 1, as #796 builds
   it).
7. Upgrade: the person records come from Phase 2b's files; the one new
   on-disk change is the `base channel` field, defaulted from today's
   permission channel. Rollback is the previous release reading the same
   files and ignoring the field.

Supersedes 0012 (extends), 0019, 0020 (registration by invite), 0022,
0046, 0081 (reach becomes the base channel), 0082. **Builds on 0128** as
#796 and #797 implement it (owner steers, owner binds, a known person claims
an open channel, a new owner clears the old bindings). Amends 0083: the
claim creates a channel for an already-known person and never registers
one. Updates `docs/channels.md`,
`docs/ui.md`, `docs/credentials.md`.

### Phase 5. One permission model (L, the hands-off goal)

Depends on Phase 1 (sandbox always) so that loosening prompts is safe, and
on Phase 3.2 (plane in its own package).

1. **Levels gain `never`.** `gate/level.go` groups carry green, yellow,
   red, never. Policy `Risk` words, `gate.auto_allow`, builtin read rules,
   the ADR-0090 reader lists and upstream `risk: read` become a shipped
   green `reads` group. Node `ask` rules become red groups with `matches`.
   Policy `deny` rules and exec `deny` sets become `never`. Legacy
   `gate.levels`, `gate.auto_floor`, profile `egress.pass` are removed after
   a one-shot migration of the owner's config.
2. **Two modes.** `attended` and `unattended` replace `ask`, `auto`,
   `skip`, `plan`. `plan` becomes a tag: read-only mounts and only the
   `reads` group runs. `Rejudged` special-casing goes; pao's own
   tools are decided once at the MCP server.
3. **"Always" writes into a green `trusted` group** on the agent or tag the
   operator chooses, replacing `policy.json`'s regex allows and the
   `Remember`/`Lookup` machinery. The approvals UI edits groups, not a
   policy file.
4. **Standing authorization** becomes "an operator-owned task's one-off runs
   `unattended` with reach = the task's tags"; `unattended_tags` becomes a
   bundle flag; `StillAsk` becomes "run this task attended". `standing.go`
   folds into mode and reach.
5. **One way to reach another host.** Keep the tag `ssh` path (the agent's
   own ssh, signing bound to tag hosts) and retire the exec tool, its 666-line
   allowlist grammar and `hosts:` config. The tag `exec` sub-key becomes a
   `never`/`trusted` group scoped to those hosts. If a harness cannot run ssh
   itself, that is the adapter's caveat, not a second mechanism. The use
   case stays whole: "update the self-hosted service on that server" is an
   agent with a tag naming the host under `ssh`, running ssh in its own
   shell, with the remote command line classified by the gate as any other.
6. Delete `gate/web.go` (the proxy's inward block covers it) and the
   `Judge` interface.

Result for "run tests and edit files unasked, and reach my home server":
nothing to write; the default `attended` mode and the open network do it.
Two concepts to know instead of eleven.

Supersedes 0004 (most of it), 0062, 0063, 0064, 0074, 0090, 0091, 0098,
0105, 0106, 0114. Updates `docs/permissions.md`, `docs/commands.md`,
`docs/tags.md`, `docs/tasks.md`. Codex: the hook is weaker (a person accepts
it in the pane once); `docs/codex.md` keeps saying so.

### Phase 6. Tags carry everything, the instance knows only its fold (L)

Depends on Phases 4 and 5.

1. **Move the rest onto the bundle:** harness built-in tools
   (`tools.keep/disable`, replacing template and `profile_defaults`),
   `inherit` categories, `account` (with a node-level default account as
   the fallback, since most personal nodes have exactly one), `secrets:
   [names]` (inverting `secrets[].tags`; a secret named by no tag is
   unreachable, and the old "a tagless secret is everyone's" default is
   dropped on purpose), `reach`
   (agents by tag, recipes to spawn, harvests to read; replaces agent-to-agent
   grants and the implicit `Launched` reach, which becomes an explicit
   `spawner` tag), `pao_tools` (which of pao's own MCP tools are offered).
   Templates keep only how-to-run; recipes keep the workdir source.
2. **One fold.** `config.Effective(tags) Capability` in `internal/config`,
   used by dispatch, gate, `mcpsrv.sync`, egress rules, `runsecret.Sync`,
   the confinement spec, harness launch and skills. Delete the per-consumer
   walks (`Mounts`, `SkillsOf`, `SSHHosts`, `DangerGroups`, `TaskAdmin`,
   `modeOf`, `pickRecipe`'s own checks).
3. **Scoped offer and projection.** `offerFor(subject)` builds the MCP tool
   list from the fold. `get_task`/`list_tasks` return a projection for
   agents: no owner, maker, trigger, transcript path or log unless the
   caller carries `task_admin`.
4. **Token scope.** The agent token carries the fold hash and the task id;
   the resolver yields `Subject{Agent, Tags, Task}` so `Carries` reads the
   session, not the registry, and the gate (Phase 1 S4) and `report_task`
   use the task id.
5. **Launch from the fold only.** Environment, mounts, settings excludes and
   the instructions file's blocks are generated from `Effective(tags)`;
   `PAO_SESSION_LABEL`, seed notes and `list_agents` stop naming backend,
   recipe, channel and previous agents unless the fold grants `reach`.
6. **Matching stays string-superset** over the fold. A task carries tags
   only; `Attachments.Tools` becomes a tag. Mode is the one per-agent
   setting outside the fold: the agent's owner flips it between
   `attended` and `unattended` from the UI, from chat (`/pao mode`) or in
   the agent's file, in either direction.
7. **An upstream declares its own operator commands.** Replaces the
   hard-coded `/pao browser` (ADR-0101). A per-agent upstream may mark a
   tool as an operator command (`commands:` on the upstream, or a tool
   annotation pao reads); pao exposes it as `/pao <name> <agent>` and in the
   UI, runs it with pao's credential and the agent's handle (ADR-0100), and
   delivers the answer to the caller alone, privately, as 0101 does today.
   pao then has no server-specific command code; the browser server
   declares "view link" and a later server declares whatever it needs.

8. **A tag may depend on another tag** (#613), checked at `pao config
   check`, at save through the store and at spawn: a missing prerequisite
   refuses, a dependency cycle refuses, and the message names the tags.
   The fold is computed over the closure.

Supersedes 0044, 0065 (point 3), 0075 (point 1, built-ins may ride a tag),
0078, 0101, 0107, 0109, 0112, 0116, 0119, 0117. Updates `docs/tags.md`,
`docs/agents.md`, `docs/tasks.md`, `docs/commands.md`.

### Phase 7. Harness contract (M, runs alongside 3 to 6)

- The contract test in `internal/backend` gains cases for: token-carrying
  hook (S4), harness home (S5), each isolation category and which the
  adapter cannot honour, tool keep/disable, transcript reading, budget
  windows. Both adapters pass; a failing category is a declared caveat, not a
  failure.
- `docs/design/adding-a-runtime.md` is rewritten against the new contract
  and the `docs/multi-runtime.md` comparison table is regenerated from the
  contract test's declared caveats.
- The Codex adapter is trimmed to the interactive path and its test ratio
  brought in line with the Claude Code adapter.

## 5. What stays out of scope

- Per-agent subuid (ADR-0099). Worth doing after Phase 1; a separate item.
- A per-user orchestrator or vault (ADR-0040). Two roles on one node cover
  the goal.
- A second shared-task-system adapter. The connector interface from
  Phase 8 is the seam; a second implementation waits for a need.
- Reactions and quote-by-id (ADR-0010 remainder), a liveness probe for
  configured agents, quiet hours. Unchanged by this plan. Showing the
  activity pao already records (active, idle, unused, last activity) for
  every agent in the UI is in the milestone as a small independent item.

## 6. Order and dependencies

```
0 ─► 1 ─► 2 ─► 2b ─► 3 ─► 4 ─► 5 ─► 6 ─► 8
                     └──────── 7 (alongside 3..6)
```

Phase 1 first because every later phase moves or rewrites code the gaps
live in. Phase 2 second because deleting the mesh shrinks the daemon before
it is split. Phase 2b (one configuration folder, text only) before the
daemon split so the stores move once, and before Phase 4 so identity is
already a file when it is reshaped. Phase 4 before 5 so the permission rewrite is written against
the final subject type. Phase 6 before 8 because an external task must
arrive as tags only. Phase 8 may start its connector work after Phase 4,
since it needs per-person attachments and nothing from 5 or 6 until the
dispatcher is touched.

## 7. Several machines without a mesh

Decided 2026-12-24 and recorded in ADR-0130. The mesh was the wrong tool
for a personal setup: it moved agents, streams, gate answers and
configuration between nodes, with master election and epochs, when the only
thing that needs to move between machines is **work**. One machine has more
CPU and memory; coding jobs should land there. Everything else (channels,
agents, people, permissions) is per machine.

So: **tasks live in a shared task system, and independent pao instances
meet only there.** Each instance is a whole pao with its own config, people,
agents and channels; none knows the others exist. Routing is by tags: an
instance takes a task only if one of its own user's agents or recipes
carries every `pao:` tag on it, so the machine with more capacity gives its
recipes a tag such as `heavy` and a task labelled `pao:heavy` can only be
taken there. No node names anywhere.

**ADR-0129 (#795) is the authority for the design**, and where this page
and the ADR differ the ADR governs. It decides the `TaskSource` connector,
trust, the per-user connection and owner, label scope, polling, status
mapping, the single active source, and, in its point 13, the shared pool:
the claim (a bucket move plus a `pao:run:<instance-id>` label and a
read-back, lowest id wins), its guarantee, paused and question as buckets,
what a lost run does, and triggers under an external source. This page
keeps only what the plan requires of that ADR and what the ADR does not
decide.

**What the plan requires of ADR-0129 before it is Accepted:**

1. **The claim is best-effort, and the page says so in those words.** A
   simultaneous race and a staggered read-back can each leave two healthy
   instances running one task, and the tie-break settles the label, never
   work already started. Automatic concurrent dispatch is therefore safe
   only for replay-safe work; non-repeatable work (a posted review, a landed
   commit) is pinned by its tags to one eligible instance, or guarded by an
   exclusive step before it acts. The acceptance test covers the staggered
   case and checks actual effects, not only the final labels. (0129 point
   13 already says this; it must stay.)
2. **`pao:run:` is reserved as claim metadata**, not a tag name, in the
   ADR's own label rule, or the claim label parks the task it claims.
3. **Two trust bounds, one per topology.** A single installation reads only
   projects the user owns and has not shared for write (0129 point 5). A
   pool is one project whose writers are all configured people of some
   installation; pao refuses to read a pool with any other writer where the
   API can list members, and the docs carry the rule where it cannot. Point
   5 as written fits only the first; the ADR must state the second.
4. **A lost run releases only by an observable criterion.** Returning to
   `pending` only if the brief was never delivered; once delivered, a lost
   run parks in `question` with the last confirmed step and needs an
   explicit retry (#725). What survives a one-off's cleanup is the task
   with its comments and report; a transcript is removed only for a task
   that carried a secret (ADR-0037; #618).
5. **Reconciliation against the full in-scope list**, not only
   updated-since, every Nth poll and after a restart.
6. **No per-task built-ins list.** ADR-0130 point 5 decides that a tag may
   carry a harness built-in and a task requests tags only; definition-of-done
   is a `## Done when` section of the description by convention.

**What this page decides and the ADR does not:**

- **Order.** The mesh is removed (Phase 2) before the shared source ships
  (Phase 8); in between, installations run independently. The connector and
  adapter may start after Phase 4 (per-person token attachment); the
  dispatcher switch waits for Phase 6 (tasks arrive as tags only).
- **The internal store shrinks to the interface.** It stays as one
  `TaskSource` implementation, but anything the interface lacks (drafts,
  priorities, accept/release, comments, edit history) goes from it too, so
  a node without a shared system has the same small task shape, not a
  second task manager.
- **Triggers.** Under an external source the system's repeating tasks cover
  scheduled work and pao's time triggers are superseded there (0129 point
  13). Whether `internal/trigger` stays at all, for agent signals, is
  decided in Phase 8 once a use is confirmed or not.
- **Outbound only.** The instance talks HTTPS to the shared system; no new
  inbound surface. The system must be reachable from every instance.

### Phase 8. Tasks from the shared task system (L)

Depends on Phase 4 (person attachments) for the connector, on Phase 6
(tasks carry tags only) for the dispatcher. Builds ADR-0129 as Accepted,
with section 7's six requirements met in the ADR first; the ADR governs the
rules, this phase lists the work.

1. `internal/tasksource`: the `TaskSource` interface from 0129 point 1
   plus `claim(id, instance)` / `release(id)` and bucket mapping, the first
   external adapter, and the internal implementation; one contract test
   over a recorded HTTP fixture for the adapter and the same test over the
   internal store.
2. Person attachment `tasksource.token` on `identity.Subject`, set with
   `pao identity attach`; `tasks.source` and the instance id in config.
3. The dispatcher's candidate source becomes the connector: poll per
   person on an interval, map labels to tags, match by the Phase 6 fold,
   claim as 0129 point 13 says, spawn the one-off as today.
4. `report_task` posts the comment and moves to `done`; a parked question
   moves to `question`; a lost run releases or parks by 0129's delivered
   criterion. Tests: interrupt after an external action and before the
   report, assert the task is parked with the last confirmed step and not
   re-dispatched; two eligible instances with a staggered read-back, assert
   effects, not labels.
5. Shrink `internal/task` to the interface's model (section 7); delete the
   task UI pages and `pao tasks` subcommands that edit what the interface
   lacks; keep a read-only "running here" view. Decide the triggers
   question (section 7).
6. Docs: `docs/tasks.md` rewritten; a new `docs/task-source.md` for setup,
   including the one-round-trip claim window.

Supersedes 0036 (points about the store), 0037 (kept: the transcript
cleanup), 0060, 0061, 0071, 0072, 0073, 0113, 0115, 0126 (kept in spirit:
a question parks the task, now as a bucket). Builds 0075 as carried by
ADR-0130 (which supersedes it whole to replace point 1) and 0129; #520
closes with #807.

## 8. One folder of text

The node is one folder, under git if the owner wants, and the only thing
needed to recreate a node. pao writes some of it; the header comment on a
file says which.

```
pao/
  pao.yaml                 node settings: listen, token_env, providers,
                           secrets, accounts, gate groups, tags   [operator]
  people/<name>/
    index.yaml             the person: operator flag, one handle per
                           provider (the identity), base channel,
                           attachments (task-system token), skills
                                                    [operator or UI]
    channels.yaml          this person's channels: conversation ids, which
                           agent answers each                [UI or operator]
    routes.yaml            this person's output routing: streams, standing
                           bindings, default agents                    [UI]
    trusted.yaml           this person's "always" answers as green groups
                                                                       [UI]
    agents/<name>.yaml     this person's agents, created from the UI and
                           persisted by pao                            [UI]
  agents/<name>.yaml       an opening for admin agents: owned by the node
                           owner, able to do more than a person's agent.
                           Not defined by this plan; the directory and the
                           owner rule are reserved, nothing else.
                                                                 [operator]
  profiles/<name>.yaml     a harness template                   [operator]
  recipes/<name>.yaml      a temporary-agent recipe              [operator]
  access.yaml              grants beyond ownership: person -> agent/tool
                           by name or tag                              [UI]
  skills/                  skill sources the tags refer to      [operator]
```

Everything else (`state_dir`) is runtime: temporary agents, harvests,
transcripts, agent tokens, the task run ledger, the message and rejected
databases, budget figures. Deleting it loses history, not a node.

Rules:

- A change made in the UI or from chat is written to its file first and
  applied by the reload that follows; pao never carries configuration that
  is not on disk.
- A change made by hand, or by an agent whose tag mounts this folder, is
  picked up by the same reload. A reload that refuses a file says which and
  keeps the last good configuration in effect.
- No binary store in this folder. Every file is YAML, diffable and
  mergeable. Runtime state under `state_dir` may use whatever suits it.
- An agent given this folder is as powerful as the operator. That is a
  deliberate tag (`pao-admin` in the examples), carried by an agent the
  operator owns, and the docs say so plainly.
- A person's agents are theirs: created from the UI, written by pao under
  `people/<name>/agents/`, launched and stopped from the UI. The top-level
  `agents/` is reserved for admin agents the node owner configures by hand;
  what an admin agent may do beyond a person's agent is an open question
  this plan leaves open on purpose.
