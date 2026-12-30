# Agent runtime capabilities

> Since [ADR 0146](../../adr/0146-configured-agents-are-withdrawn.md) every agent starts from a profile; where these notes describe configured or temporary agents, they record the code as it was then.

Design evidence for [#575](https://github.com/yaad-index/personal-agent-orchestrator/issues/575)
and [ADR 0122](../../adr/0122-agent-runtime-through-the-backend-adapter.md).
This describes the checkout at `aef5923`. Only Claude Code is registered.
The Codex column describes candidates for investigation, not supported settings.

See the [runtime conformance suite](runtime-tests.md) for current test commands and coverage.

## Evidence and limits

- Claude Code was unavailable locally. The [adapter tests](../../internal/backend/claudecode/adapter_test.go)
  include a 2.1.353 trust prompt. The [subscription tests](../../internal/backend/claudecode/subscription_test.go)
  use 2.1.345 status data. Those versions identify fixtures only.
- Local Codex CLI 0.179.0, tmux 3.4. Checked `codex --help`,
  `codex features list` and `codex migrate-rollouts --help`. In a fresh
  directory with empty HOME and CODEX_HOME, an isolated tmux server and
  no credentials, `codex --strict-config --no-alt-screen` reached the
  sign-in menu. No login, model request or history migration was performed.
  Sign-in is a blocked startup state, never a ready prompt.
- Linked upstream documentation is rolling. Treat documented options as
  candidates until a contract test verifies them on the target CLI version.

## Capability matrix

| Operation | Claude Code in pao | Codex evidence and required verification |
| --- | --- | --- |
| Launch, model and provider | Profile startup command plus adapter-owned flags and environment | CLI exposes `-m`, `--profile` and strict config. [Provider configuration](https://developers.openai.com/codex/config-reference/) belongs in trusted config. Verify the effective model and provider and reject conflicting overrides. |
| Authentication and network | Account login checks, proxy injection and backend host declarations | Sign-in menu offered ChatGPT, device code and an API key or another provider. Verify each supported mode under confinement, including refresh, explicit host access and no fallback to the operator's login. |
| Prompt and task delivery | Control plane pastes prefixed input via tmux and handles trust menus | Startup observed only. Capture ready and blocked fixtures after login. Verify multiline paste, submission exactly once and a second turn in the same session. |
| Transcript and replay | Adapter derives a per-workdir project directory and parses JSONL into core.Entry | [Hook fields](https://developers.openai.com/codex/hooks/) include session identity and a nullable transcript path whose format can change. CLI help mentions paginated history. Verify a live readable source, record boundaries, tool IDs, duplicate representations and final replies. Never select the newest file across agents. |
| Stop, restart, end and adoption | Control plane manages tmux. Daemon restores known sessions and follows from the tail | Test two live sessions, restart pao and verify identity, output routing, tokens and MCP reconnection. CLI resume is a new process and cannot prove live adoption. Check cleanup leaves the other session intact. |
| Instructions, settings and isolation | Adapter owns settings sources and exclusions. Confinement masks selected home paths | Use an isolated CODEX_HOME as a starting point. Seed user, parent and provisioned project settings independently. Verify forbidden instructions, hooks, MCP servers and skills never load, including after trust. |
| Skills and memory | pao copies tag skills and writes an instruction block. Adapter can set a mounted auto-memory folder | Verify the profile instruction file is loaded and only allowed skills are visible. Local feature list showed memories disabled. Test isolation and relocation separately. Refuse a required native memory folder without proven support. |
| MCP | Adapter injects pao's endpoint and uses strict server selection when required | [MCP configuration](https://developers.openai.com/codex/mcp/) supports HTTP and environment-based bearer tokens. Verify compatibility with pao's token delivery, absence of unintended servers, per-agent identity and recovery. |
| Tool restrictions and approval | Adapter builds deny settings and a gate hook. pao owns the decision | Local feature list showed hooks enabled. [Hook documentation](https://developers.openai.com/codex/hooks/) describes pre-tool denial. The cloud failure warning does not establish local semantics. Verify coverage and failure cases below before permitting gated tools. |
| Context and compaction | Context reader supplies usage to the shared policy. Held input resumes after observed compaction | [Interactive commands](https://developers.openai.com/codex/cli/slash-commands/) document `/compact`. Verify current context versus cumulative usage, completion signals, timeout and ordered release of held input. |
| Account usage | Status line supplies subscription windows to the account meter | No compatible account meter verified. Require evidence of account scope, windows, reset times and stale readings before enabling metered accounts. Session token counts cannot establish a subscription balance. |

## Code audit and ownership

Paths below are relative to [internal](../../internal/).

| Existing code | Keep shared | Adapter responsibility or gap |
| --- | --- | --- |
| `backend/backend.go`, `backend/parts.go`, `backend/builtin`, `config` | Table, profile validation and capability checks | Extend existing optional parts only where necessary. Check effective settings again after defaults and tags. An unregistered command with full inheritance is not a managed Codex integration. |
| `daemon/daemon.go`, `daemon/login.go`, `egress` | Launch ordering, token files, network confinement and renewal scheduling | Move both literal renewal commands from login notices to the account adapter. Keep credential values out of commands and notices. |
| `control/control.go`, `tmux`, `daemon/lifecycle.go`, `daemon/adopt.go` | Launch, paste, holds, menu polling, stop, restart, live session discovery and restoration | Supply readiness and prompt rules. Reattach the correct transcript without replaying old output. Preserve reports of unknown, tokenless or disconnected sessions. |
| `daemon/temp.go`, `mirror/mirror.go`, `compact/gauge.go`, `core/transcript.go` | Temporary agent lifecycle, following, replay, filtering and context policy | Keep the existing file reader. Verify session ownership before using a directory locator. Share the same resolution across replay, gauge and deletion. |
| `daemon/skills.go`, `skills/deliver.go`, `temp/manager.go`, `workdir` | Tag selection, copying, seed blocks and safe file access | Verify the profile's instruction destination, native memory controls and private directories. Preserve existing profile overrides. |
| `gate`, `mcpsrv`, `budget`, `backend/parts.go` | Approval policy, tool authorization and budget decisions | Translate hook payloads and meter reports. Table.Hooker rejects an unnamed hook once two implementations exist. Test a surviving legacy session and document restart requirements before enabling a second hook. |

## Checks that determine feasibility

1. **Output ownership.** Run two agents concurrently with distinct markers.
   Delay the first write, interleave turns, compact, restart pao and end one
   agent. Check live output, replay, context and remaining files against
   both markers. If the CLI supplies no usable transcript, stop and bring
   the evidence to the operator before considering a different mechanism.
2. **Gate enforcement.** In a disposable directory, use a harmless marker
   write as the observable action. Test allow, deny, absent gate, timeout,
   malformed reply and missing hook executable for each exposed execution
   path. Only allow may produce the marker. Verify tool exclusions even
   when a project attempts to re-enable them. Refuse profiles whose required
   protections cannot be enforced.
3. **Compatibility.** Run existing Claude fixtures unchanged. Exercise
   [ADR 0121](../../adr/0121-running-and-temporary-agents-are-one-launchable-instance.md)
   controls for both launch origins. Restart pao with one live and one
   stopped operator-launched agent. Verify only the live reader reattaches,
   the stopped agent remains restartable without an unknown-session warning,
   and ended agents stay absent. Check simultaneous profiles and old unnamed
   hooks. Keep live checks separate from deterministic fixtures
   and remove credentials and personal content from captures.

These checks inform #571 and #572. Implementation and live conformance
coverage belong to #573, #574 and #576. Operator instructions follow verified behavior
in #577.
