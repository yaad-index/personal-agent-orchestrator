# Adding a coding-agent runtime

Start with the [shared harness contract](../../internal/backend/builtin/contract_test.go).
Each entry in [builtin.Table](../../internal/backend/builtin/builtin.go) needs
one matching contract. A new CLI supplies an adapter, transcripts, native
fixtures and operator guidance. The [node runtime](../../internal/daemon/runtime.go)
owns session control, token issuance, delivery, adoption and output following.

Read [ADR 0122](../../adr/0122-agent-runtime-through-the-backend-adapter.md)
and [ADR 0077](../../adr/0077-only-a-backends-adapter-knows-its-backend.md)
before adding an interface. Keep backend names inside the adapter package
and the built-in table. The node receives its adapters through the injected
`backend.Table`.

## 1. Observe the CLI in a disposable home

Record the CLI version, interactive command, ready prompt and blocking
menus. Start two sessions. Identify each session's primary transcript and
check what happens after a restart. Capture a sanitized assistant message,
a tool call and any budget reports. Remove tokens, user paths and account
identifiers from fixtures.

Check which user and project settings, hooks, plugins, credentials, skills
and memories the CLI loads. Exercise missing hooks, denials, timeouts and
crashes. Reject a profile if the CLI cannot enforce its requested limits.
Trust prompts require an explicit policy.

## 2. Register the adapter and declare its contract

Create a package under `internal/backend/` with a stable `Name` and an
`Adapter`. Implement [backend.Adapter](../../internal/backend/backend.go)
and add `yourpackage.Name: yourpackage.Adapter{},` to `builtin.Table`.
Use `Isolates` for categories the CLI can exclude, `Owned` for conflicting
startup options and `Command` for the effective launch. Validate templates
and resolved instances through `ProfileChecker`.

Add a fixture keyed by that same name to `contracts`. Run the following
checks as you implement the [capability interfaces](../../internal/backend/parts.go).

```sh
go test -count=1 -v ./internal/backend/builtin -run 'TestHarness|TestHookIdentityByToken'
```

| Case | What to supply |
|---|---|
| Isolation | Declare required categories in `mustInherit` and prohibited ones in `cannotInherit`. The test tries each category both ways and checks it against `Isolates` and the profile validator. |
| Tools | Choose a tool to keep and another to disable. Set `rejectsAll` if disabling everything is unsupported. Declare tools needed to reach PAO in `PaoNeeds`. Verify effective exclusions at native launch too. |
| Transcript | Set `format` and provide one native `message` record that reads as an assistant reply containing `hello`. Register the reader and directory through `Transcripter`. |
| Budget | For each reported meter, provide a native status or transcript record with 35% weekly usage and 20% five-hour usage. For a weekly-only plan, set `weeklyOnly` and omit the short window. Leave the map empty for an unmetered CLI. |
| Home | Set `homeEnv` and the minimal startup command. Provide a `HarnessHomer` or bind the session home at launch. Set `workdirRefusal` to the expected error text if a second agent must be refused the same directory. |
| Gate | Implement `Hooker`. Exercise the real PAO hook with valid, missing and contradictory identities. If the CLI uses a different event or decision format, supply its native fixture in the [hook test](../../internal/backend/builtin/hook_test.go). |

Keep credentials out of arguments, generated settings and diagnostics.
Use the MCP server and token environment references from the launch.
Declare paths to preserve, mount or hide through `Keeper`, `Homer`,
`SessionHomer` and `Hider`. Check provisioned workdirs independently of
configured homes. A profile needs confined settings and a gate that can
be verified on every adoption.

## 3. Check behavior across sessions

Deliver through tmux and bind live output, replay, context and cleanup to
the same transcript. Use `TranscriptBinder` and `core.TranscriptLocator`
where necessary. A missing first record can wait. Ambiguous ownership
must block delivery. Use `Prompter` and `Readiness` for requirements beyond
the pane pattern.

Add a mixed-node fixture and native gate cases following the
[conformance guide](runtime-tests.md). Check a live daemon restart with
two sessions and confirm failures leave other agents untouched. Include
an opt-in smoke test for the installed CLI.

## 4. Publish the comparison and setup instructions

Add a linked title and workflow notes for the adapter in the
[comparison declarations](../../internal/backend/builtin/comparison_test.go).
The generator combines these operator notes with the tested caveats,
meter windows and reader formats. It replaces only the marked table in
[Compare workflows](../multi-runtime.md#compare-workflows). An ordinary
test run fails if the checked-in table is stale.

```sh
go generate ./internal/backend/builtin
git diff -- docs/multi-runtime.md
go build ./...
go vet ./...
gofmt -l .
golangci-lint run
go test -race ./...
```

Document the template, credential setup, restrictions and recovery steps
outside the generated section. Extend `TestDocumentedRuntimeUpgrade` in
[the CLI tests](../../cmd/pao/main_test.go) so the published files load
alongside the existing profiles.
