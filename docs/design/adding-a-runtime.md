# Adding a coding-agent runtime

Read [ADR 0122](../../adr/0122-agent-runtime-through-the-backend-adapter.md)
and trace one launch through [nodeRuntime](../../internal/daemon/runtime.go).
The node implements [core.AgentRuntime](../../internal/core/runtime.go).
It owns the session, tokens, policy, adoption, delivery and output follower.
Keep the existing control plane and tmux driver. A new CLI supplies an
adapter and its transcript format.

## 1. Establish what the CLI can enforce

Use a disposable home and workdir. Record the CLI version, interactive
command, ready prompt, blocking menus, native tool events and where two
simultaneous sessions write their results. Check what happens when the
hook is missing, denied, times out or crashes. Verify which settings,
project files, plugins, credentials and memories it loads. Limit supported
profiles to combinations you can enforce. Never accept a trust prompt on
behalf of the operator without an explicit trust policy.

## 2. Implement the adapter

Create a package under `internal/backend/` with a stable `Name` and an
`Adapter`. See [the launch contract](../../internal/backend/backend.go)
and [capability interfaces](../../internal/backend/parts.go). Add compile-time
interface checks such as `var _ backend.Adapter = Adapter{}`.

| Interface | Implementation |
|---|---|
| `backend.Adapter` | `Isolates` lists categories you can exclude. `Owned` identifies conflicting startup options. `Command` translates the resolved profile and launch into a `backend.Start`. |
| `backend.ProfileChecker` | Validate templates and resolved instances, including the transcript path once the workdir is known. Recheck effective requirements at launch. |
| `backend.Hooker` | Parse native calls into pao actions and encode the decision in the CLI's format. Reject unknown actions. Install the supplied hook and fail closed on errors. |
| `backend.Transcripter` | Return the format, a reader producing normalized `core.Entry` values and a directory for the agent editor. Match the reader's format to the template. |
| `backend.TranscriptBinder`, `core.TranscriptLocator` | If needed, reserve the instance before following and resolve its unique live source on the reader. A missing first record can wait. Refuse ambiguous ownership. |
| `backend.Prompter`, `backend.Readiness` | Describe startup menus and any prerequisite beyond the pane pattern. Readiness is checked on adoption too. |
| `backend.ToolDisabler`, `backend.Egresser` | Declare tool exclusions only if enforced. Report required provider hosts for egress. |
| `backend.ContextReporter`, `backend.StatusLiner`, `backend.Meterer` | Add context, status and account readings independently when supported. Keep them separate from conversation output. |

Use the supplied MCP server, URL and token environment references.
Keep credentials out of argv, generated settings and diagnostics. Inspect
`Keeper`, `Homer`, `SessionHomer` and `Hider` for directories the runtime
must preserve, mount or hide. Verify confined and unconfined behavior.
Reject unsupported login delivery, memory mounts or provisioned workdirs.

Use [Claude Code](../../internal/backend/claudecode/adapter.go) for a
settings-driven launch and [Codex](../../internal/backend/codex/adapter.go)
for a private home with a session-specific transcript. Deliver prompts
through tmux and read replies from transcripts. Bind live output, replay,
context and cleanup to the same source.

## 3. Register and verify

Import the package in [builtin.Table](../../internal/backend/builtin/builtin.go)
and add `yourpackage.Name: yourpackage.Adapter{},` to the table. The node
discovers readers and other capabilities by interface. Keep backend names
and CLI-specific branches out of the daemon, core and UI.

Add a mixed-node fixture and native gate cases following the
[conformance guide](runtime-tests.md). Check a live daemon restart with
two sessions and confirm failures leave other agents untouched. Include
an opt-in smoke test for the installed CLI. Run the default checks from
the repository root.

```sh
go build ./...
go vet ./...
gofmt -l .
golangci-lint run
go test -race ./...
```

Add the template, credential setup, restrictions and recovery steps to
the [operator guide](../multi-runtime.md). Extend
`TestDocumentedRuntimeUpgrade` in [the CLI tests](../../cmd/pao/main_test.go)
so the published files load alongside the existing profiles.
