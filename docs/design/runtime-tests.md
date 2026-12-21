# Runtime conformance

Run these checks from the repository root with the Go toolchain from
`go.mod`, tmux, a POSIX shell and permission to open loopback and Unix
sockets. They run in the default race suite. No CLI installation or account
is needed for this group.

```sh
go test -race -count=1 -v \
  -run 'TestRuntimeConformance|TestRuntimeLaunchAndAdoption|TestATemporaryAgentIsSpawnedUsedAndKilledWithItsOutputHarvested' \
  ./internal/daemon ./cmd/pao
```

Check the verbose output for skips. Without tmux the node tests skip.
A successful gate test alone leaves the session lifecycle untested.

- The [mixed node](../../internal/daemon/conformance_test.go) uses real
  tmux and the node's adapters with simulated CLIs. Each fixture goes
  through first delivery, adoption at the same address, another delivery,
  restart, fresh delivery and stop. A duplicate or misrouted reply fails
  the sender and text checks. Two independent Codex workdirs exercise the
  same reader concurrently. A tag gives only one agent a file-held secret.
- The [gate tests](../../cmd/pao/hook_test.go) exercise the native parsers
  and replies through a local gate socket. They check different decisions
  for two callers and denial when the gate is unavailable. A simulated
  hook review cannot establish that a real CLI enforces its hooks.
- The [temporary agent test](../../internal/daemon/temp_test.go) covers
  spawn, delivery, end, harvest, deregistration and workdir cleanup with
  the Claude adapter. Codex requires an operator-owned workdir. Leave it
  out of provisioned runs until it can isolate project settings.

## Real CLI smoke tests

Use `-count=1` to check the installed version. Each command skips if its
CLI is absent. The interactive tests also skip without tmux.

```sh
go test -tags contract -count=1 -v -run '^TestContract$' ./internal/backend/codex
```

The Codex test uses a disposable home, a local MCP server and synthetic
credentials. Each case launches the installed CLI twice in tmux, reviews
the fixture hook once and checks both replies in the transcript.

- `chatgpt` uses a synthetic native session and a loopback TLS server
  reached through the real egress tunnel. The fixture checks the ChatGPT
  account and bearer token with an unrelated API key in the environment.
  Both native cases send synthetic rate-limit headers and verify both
  percentages and reset times through the installed CLI's rollout.
  Use `-run '^TestContract$/^chatgpt$'` for this case alone. Real browser
  sign-in, device login, token rotation and billing require a separate
  operator-authorized check.
- `workspace` runs the same native contract with a named subscription
  and a workspace UUID in the synthetic login. The mixed node runs two
  independently signed-in workspace fixtures through adoption and restart.
- `direct` gives the CLI a generated API key for a local HTTP server.
- `injected` gives the CLI the placeholder and trust bundle from pao's
  open egress proxy. The proxy maps `a.test:443` to a local TLS server
  and refuses other upstream destinations. The server requires the real
  fixture key in the bearer header. The test checks a successful injection
  for the tagged agent on each launch.

To run just the proxy case, use `-run '^TestContract$/^injected$'`.
None of these cases needs a paid account. These tests cover CLI and proxy
interoperability. They leave live provider access, service configuration
and confined networking to deployment checks.

For Claude Code, use a test account with onboarding complete. Skip these
commands if it is unavailable. The first records trust for temporary
directories in the CLI's state. The second makes a billable model call
and checks transcript replay.

```sh
go test -tags contract -count=1 -v -run '^TestContractTrustQuestion$' ./internal/backend/claudecode
go test -tags contract -count=1 -v -run '^TestContract$' ./internal/backend/claudecode
```

## Adding a runtime fixture

Add a profile initializer to the mixed node's fixture map and install a
local stand-in executable in the test's temporary PATH. Have it reach the
ready pattern and echo the pasted line in the runtime's native transcript
format. Use a separate workdir for each instance. Keep the existing
lifecycle assertions shared. Supply the runtime's native request and
reply format in the gate test if it differs from the Bash envelope.
Exercise unsupported requirements with a launch refusal. Put tests that
require the installed CLI behind the `contract` build tag in its adapter
package and document the account, cost and skip conditions here.
