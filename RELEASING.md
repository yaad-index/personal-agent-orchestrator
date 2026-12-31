# Releasing

pao is released with [release-please](https://github.com/googleapis/release-please),
from [Conventional Commits](https://www.conventionalcommits.org/). A release is a
git tag (`vMAJOR.MINOR.PATCH`), a GitHub Release, and its entries in
`CHANGELOG.md`.

## Pull request titles

The repository merges by squash only. The squash commit's subject is what
release-please reads, and it becomes the changelog line as written. GitHub's
default subject is the pull request's title, except for a pull request with one
commit, where it is that commit's subject. So merge with the title given
explicitly (`gh pr merge <n> --squash --subject "<title> (#<n>)" --body ""`),
and keep every commit subject conventional as well. **The title is the changelog
entry**:

```
<type>(<scope>): <what changes, in the present tense>
```

- `feat`: a change in what pao does, visible to whoever runs it. Bumps the minor version.
- `fix`: a defect corrected. Bumps the patch version.
- `perf`, `revert`, `deps`: listed, and bump the patch version. `deps` is
  Dependabot's prefix for dependency updates.
- `docs`, `test`, `refactor`, `build`, `ci`, `chore`, `style`: not listed, no
  release. Use one of these for a change that alters nothing pao does when it
  runs, whatever files it touches. An ADR is `docs(adr)`.

These are set in `release-please-config.json`; any other type is dropped from
the changelog. The scope is the package or area the change is about (`comm`,
`config`, `ui`, …); a change spanning several takes the main one, or none. A breaking change takes a
`!` after the type or scope (`feat(config)!: …`). While the version is below 1.0.0
it bumps the minor version, not the major.

The `pr-title` check (`.github/workflows/pr-title.yml`) fails a pull request
whose title is not of this form, or, for a pull request with one commit, whose
commit subject is not. Its list of types is a copy of the one in
`release-please-config.json`; change both together.

A squash merge leaves the commit body empty (`--body ""`), so footers such as
`BREAKING CHANGE:` or `Release-As:` in a pull request's description never reach
`main`; put what release-please must see in the title.

## Cutting a release

1. The `release-please` workflow keeps one release pull request open. It updates
   itself as commits land on `main`.
2. Review it by the commit range, not by its own diff, which is generated from
   that range: `git log v<last>..origin/main --format=%s` lists every subject
   since the last release, and each `feat`/`fix`/`perf`/`revert` should appear in
   the changelog and nothing else.
3. Merge it under the usual rule: two approvals and green CI. Merging it tags
   the release and publishes the GitHub Release.

Without a `RELEASE_PLEASE_TOKEN` secret, CI does not start on the release pull
request by itself; close and reopen it once to start it.

The first release is `0.1.0`. History before release-please was set up is not
in the changelog: it starts from the first conventional subject merged after it.

## Release assets

When the `release-please` workflow publishes a release, the same run builds pao
from the release's tag and attaches to that release:

| Asset | What it is |
|---|---|
| `pao_<version>_linux_amd64` | pao for Linux on x86-64 |
| `pao_<version>_linux_arm64` | pao for Linux on 64-bit ARM |
| `SHA256SUMS` | the SHA-256 of each binary above, in `sha256sum` format |

`<version>` is the release's semver without the tag's `pao-v` prefix: tag
`pao-v0.16.0` publishes `pao_0.16.0_linux_amd64`. Each binary is built with
`CGO_ENABLED=0` and `go build -trimpath`, stamped like `make build`: `pao
version` prints the tag (`pao-v0.16.0`), the commit it was built from and the
build time. Only Linux is built; on other systems pao runs without its
sandboxing, so build it from the tag there.

The assets appear a few minutes after the release itself, once the build jobs
finish. To fetch and verify one:

```
gh release download pao-v0.16.0 \
  --repo yaad-index/personal-agent-orchestrator \
  --pattern 'pao_0.16.0_linux_amd64' --pattern SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
chmod +x pao_0.16.0_linux_amd64
./pao_0.16.0_linux_amd64 version
```

`sha256sum --check` must print `pao_0.16.0_linux_amd64: OK`; anything else means
the download does not match the release.

## Build update contract

The internal updater consumes the same Linux assets and `SHA256SUMS` listed
above. Keep the release tag, asset names and checksum format in sync with
`internal/update`. A release is usable for a platform only when both its
binary and a single matching checksum entry are available. The checksum
checks the download against the published manifest. Both files depend on
the integrity of the release.

The installer stages the verified binary beside the executable and keeps
the old executable in `<binary>.update/previous` until the new build is
ready. Its supervisor must provide reversible configuration migration and
report whether the new process reached readiness. Replacing the supervisor
itself with the new process would leave no caller to handle startup failure.
On failure the installer restores the old executable, undoes migration and
asks the supervisor to restart the old build. A failed recovery leaves
`<binary>.update` in place and blocks another install pending inspection.

This is internal plumbing for ADR-0137. There is no agent-facing update
command yet.
