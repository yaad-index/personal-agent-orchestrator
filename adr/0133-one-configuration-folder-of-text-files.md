# ADR 0133: One configuration folder of text files, people as directories

**Status:** Partly implemented (points 4, 5, 8 and 9 are not built: people, grants, invites and route files still live in pao's state, UI and chat edits bypass the folder, and the import never runs)

**On acceptance, supersedes** the storage points of 0005, 0019, 0020, 0023, 0029, 0056, 0082, 0083, 0087 and 0088, and extends 0120 (a reload also follows pao's own writes). Refs #801.

## Context

What the operator decides is kept in seven places: `pao.yaml`, `managed.yaml`, and, in the state directory, `grants.json`, `bindings.json`, `streams.json`, `channel-defaults.json`, `policy.json`, `shared-logins.json`, and the persons and handles of `identity.db`. Most are written by pao, none can be diffed together, and deleting the state directory loses the node, not just its history.

## Decision

1. **Configuration is what the operator decides; state is what pao learns while running.** Configuration lives in one folder of YAML beside `pao.yaml`; state lives under `state_dir` and may use any store. Nothing in the folder is binary.

2. **The layout:** `pao.yaml` (node settings; the operator's), `access.yaml` (grants beyond ownership), and `people/<name>/` with `index.yaml` (operator flag, one handle per provider, base channel, tags, skills, attachments), `channels.yaml`, `routes.yaml` (streams, standing bindings, default agents) and `trusted.yaml` (remembered allows). The directory's name is the person's subject name. A folder is on this layout when `people/` exists; until then `managed.yaml` is read as before. On this layout `managed.yaml` is ignored and left as the original a downgrade reads.

3. **A channel belongs to its owner's directory. A channel with no person stays in `pao.yaml` `channels:`** as operator configuration.

4. **One writer: `config.Store`.** Every change from the UI or chat is a method on it. It applies the change to a candidate of the folder, runs the full load check and the registered adapter checks on the candidate, **refuses before writing** if that fails, then writes only the file the change names (temporary file, fsync, rename, mode 0600). A file pao writes begins with a header saying so.

5. **Applying.** A change to a reloadable setting is swapped in by the store itself. `Bindings` and `Accounts` stay restart-only (0120 point 3): the store writes the file and reports "written, takes effect at next restart". The three per-person files (`routes`, `trusted`, `channels`) and `access.yaml` are reloadable. Hand edits are applied by `pao reload`, SIGHUP or the UI button; there is no file watcher. A refused reload names the file and keeps the last good configuration.

6. **`pao.yaml` is the operator's.** pao rewrites only its `accounts:` key, as a YAML node edit that keeps every other key and comment, and adds a note at the top once.

7. **A handle, a (provider, id) pair, belongs to one person.** A folder in which two people share one is refused at load, naming the files.

8. **Pending invitations are runtime records.** They move to a small bbolt `invites.db` in `state_dir`, so `identity.db` is no longer opened. `messages.db` and `rejected.db` stay bbolt.

9. **Import.** The first start writes the folder from an older node's files. The originals are never modified or removed (a downgrade reads them as before); `identity.db` is opened read only. The import is idempotent, logs every file it writes, drops and says what the old loader would have dropped as stale, and checks the whole folder before writing any of it. A node that has the folder is not imported again.

## Consequences

`git init` in the folder makes every UI change a diff. A node is recreated from its folder alone. `budget-overrides.json` is not carried (#817). `shared-logins.json` records the session labels of shared logins, which are runtime, and stays in the state directory.
