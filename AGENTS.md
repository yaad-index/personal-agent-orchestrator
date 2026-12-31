# AGENTS.md

Orientation for agents and contributors working **on** pao. To understand what
pao is, read the [README](README.md). The design lives in the architecture
decision records under [`adr/`](adr/README.md); read the ADR that governs an
area before changing it.

## The shape

One node daemon per machine routes input to coding-agent harnesses. The agent
is driven terminal-in (a paste through the terminal driver) and transcript-out
(the harness's own session transcript, never scraped from the terminal). The
core depends on nothing concrete, so the backend, the terminal driver, the
stores and the human channel stay swappable (ADR-0002).

## Package layout

```
cmd/pao/        thin CLI (Kong): parse flags, wire collaborators, run
internal/core/  the engine: domain types and the collaborator interfaces
internal/daemon/  node wiring and session lifecycle
internal/egress/  confinement plane, with proxy/ for outbound traffic and confine/ for sandbox setup
internal/...    one package per concern, added as each ADR is built
adr/            architecture decision records
```

Behaviour lives in `internal/<concern>`; `cmd/pao` only parses and wires.

## Conventions

- Go 1.26, standard library first. A new load-bearing dependency is called out
  in the PR that adds it.
- Tests use testify (`assert` / `require`). `go test -race ./...` is the
  default run.
- Lint with golangci-lint v2.11.4 (the version CI pins); format with gofmt.
- pao's own files use generic, pao-namespaced names (`.pao.*`), never a
  backend's name (ADR-0002, ADR-0011).
- Name only the coding-agent harness and the terminal driver in code, comments
  and docs. Everything else is described by its role.
- Everything specific to one harness lives in its own backend package
  (`internal/backend/codex`, `internal/backend/claudecode`): its flags, files,
  paths, session handling and screen details. No other package names a
  harness or depends on its behaviour; core code reaches a harness only
  through the backend interfaces, and `internal/backend/builtin` is the one
  place that registers the adapters. A feature one harness lacks is reported
  by its adapter, not special-cased elsewhere.
- ADRs are immutable once Accepted: a change is a new ADR that supersedes it.
  Detail the ADRs leave open is decided in code and captured afterwards.
- A design that changes behaviour or the access model is written as an ADR,
  not as a document under `docs/design/`, even when an issue asks for a
  "design doc". `docs/design/` holds guides and explanations that decide
  nothing.
- The operator docs in `docs/` describe what is built. A change to what an
  operator sees (a setting, a command, a UI page, a refusal, a default) updates
  them in the same PR. A gap the docs name is an open issue, listed in
  `docs/README.md`.
- Code PRs merge on two reviews and green CI. An ADR change also needs the
  operator's approval.
- Every PR title and every commit subject is a conventional-commit subject,
  `<type>(<scope>): <what changes>`, with a type from RELEASING.md
  (`feat(comm): …`, `fix(config): …`, `test(task): …`, `docs(adr): …`).
  release-please reads only the subjects that land on `main` and drops any
  other: a `feat` or `fix` merged as `Announce restarts in chats` never
  reaches the changelog or bumps the version.
  - Choose the type by what changes for whoever runs pao, not by the files
    touched: `feat` for new behaviour, `fix` for a defect, and `test`,
    `refactor`, `docs`, `ci` or `chore` for a change pao does not show when it
    runs.
  - A single-commit PR is squashed under its commit's subject, not its title,
    so the commit subject must be conventional too. Merge with the title as
    the subject, never GitHub's default:
    `gh pr merge <n> --squash --subject "<the PR title> (#<n>)" --body ""`.
  - Before you merge, read the title once more. A title that is not
    conventional is fixed (`gh pr edit <n> --title …`) before the merge, not
    after; once merged, the subject on `main` cannot change.
  - The `pr-title` check (`.github/workflows/pr-title.yml`) fails a PR whose
    title, or whose single commit's subject, is not one of these subjects.

## The management UI

The UI's source is in `ui/` (Svelte 5, Vite, TypeScript, versions pinned in
`ui/package.json` and its lock file). Its build is committed under
`internal/webui/dist`, embedded in the binary and served at `/ui`, so building pao
needs no Node. After changing `ui/`, run `npm ci && npm run check && npm run build`
in `ui/` and commit the new `dist`. CI builds it again and fails if the committed
files differ. The page's content security policy allows nothing inline: no inline
scripts, no `style` attributes and no runtime-injected styles.

## Checks before a PR

```
go build ./... && go vet ./... && test -z "$(gofmt -l .)" && golangci-lint run && go test -race ./...
```
