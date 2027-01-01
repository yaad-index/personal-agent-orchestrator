# ADR 0136: Launch agents from profiles and tags

**Status:** Partly implemented (a running agent is matched by tags alone, not by the task's profile, and a launch adds a tag named after its profile)

On acceptance, supersedes the recipe selection rules of 0107 and amends 0006, 0065, 0068, 0089, 0096 and 0126 where they refer to recipes. Refs #896.

## Context

A profile such as `claude-opus`, `codex-astra` or `claude-sonnet` already identifies the provider, model and account. Wrapping it in a recipe couples that choice to a fixed set of grants and forces dispatch to guess which startup and instructions a task meant by its tags. The caller can state both choices directly.

## Decision

**Remove recipes.** A named profile defines how an agent runs. The caller supplies the tags it will carry. These two inputs suffice for a fresh launch.

A profile represents a complete runtime configuration. Authoring and review can share one profile when only the grants or job directions differ. Use tags for grants and task `how` for job directions. If review requires a different instructions file or working-directory source, give it a separate profile even on the same model and account. Keeping those choices on the profile lets the operator inspect what will run without resolving competing settings from tags or allowing a task to replace the startup environment.

```sh
pao spawn claude-opus --tag reports
pao tasks create --profile claude-opus --tag reports --title Report \
  --description 'Summarize the week.' --done 'The summary is posted.' \
  --how 'Group by project.'
```

The first argument of `spawn` names a profile. Chat, the UI, the API and `spawn_agent` use the same profile selector and tag list. Remove the recipe catalog, loader, commands, endpoints, picker and matching logic. There is no inline launch object, base definition, override chain or tag-based search for a profile.

### Where the settings live

| Setting | Destination |
| --- | --- |
| Name and description | The profile's identity and description. |
| Backend, model, account, inheritance, startup and transcript | One profile, including the startup command, readiness checks, transcript format and optional path. Keep backend defaults and startup placeholders. |
| Instructions and working directory | The profile names the instructions file and supplies the fresh workdir source, either a map of relative file paths to contents (including instructions) or a Git URL with its default ref and directory. With no source, provision an empty private workdir. |
| `share_login`, tools, levels, budget, message prefix and compaction policy | Profile settings, under the same validation, account restrictions and isolation rules as before. A task cannot override login policy or startup. |
| Tags | Repeat `--tag` on spawn or task creation. A trigger uses `task.tags`. These are the full requested tags. No hidden tags come from the profile. |
| Checkout | Optional `--checkout` on spawn or task creation, or `task.attachments.checkout` on a trigger. It replaces only the ref of the profile's Git source. Reject it without that source or alongside a harvest seed. |
| How | Optional `--how` or `task.how` describes this job. It travels with the task and never changes the profile's instructions or command. |

### Tasks and triggers

Require one profile name and the task's tags when creating a dispatchable task, promoting a draft or setting a task trigger. A trigger stores exactly the fields it will pass to task creation. Each firing copies the profile name and tags to the task. Signal payloads cannot select a different profile.

```yaml
name: weekly-report
signal: {kind: time, weekly: "Sun 07:30"}
task:
  profile: claude-opus
  tags: [reports]
  title: Report
  description: Summarize the week.
  done: The summary is posted.
  how: Group by project.
```

At submission, check every requested tag against the **tags registry in the node configuration**. Apply this check on direct spawn, task creation, draft promotion, trigger creation or update, and each trigger firing. The registry alone defines valid tags. A reference on an agent, profile or trigger cannot define one. If any tag is absent, reject the submission before starting an agent or queuing a task. Name the offending tag in the diagnostic, for example `undefined tag "reprots" in node configuration`. Checking again at firing catches tags removed since the trigger was saved.

Also validate the named profile and the caller's authority to use it and the tags at submission. Recheck registry membership, current grants and profile availability at dispatch. A running agent may take the task only if it matches the selected profile, covers the requested tags and satisfies the existing assignment checks. Checkout and dedicated output still require a fresh one-off. When a one-off is needed, start it with that profile and exactly the task's tags. If it cannot run yet, keep the task waiting with the reason. Never switch profiles to find headroom.

Keep secret references on the task (`--secret`, `task.attachments.secret`). Check secret tag access and attached tool reach as before. Resolve credentials per run. Priority (`--priority`, `task.priority`) keeps the node default, ordering and operator-only budget exemption rules of 0113. Selecting a profile grants no extra authority.

### Harvest and resume

Keep harvesting, retention, inspection and **Launch from this**. A new harvest records the profile, source agent and seed ancestry. Start from an old or new harvest with the same launch inputs plus a seed.

```sh
pao spawn codex-astra --tag reports --seed "$harvest_id"
```

Copy the complete readable local harvest, including `.git`, into the new private directory in place of fresh files or a clone. Keep the continuation note in the profile's instructions file and the existing refusal when no such file is configured. The selected profile and requested tags determine the new run. The seed supplies files only. Task one-offs still start fresh.

Keep the readership and lineage limits of 0089 and 0096. The operator may choose any readable complete harvest, including one with no recorded origin. An agent may seed only from its own permitted lineage. `--seed latest` selects the newest complete harvest in the selected profile’s lineage that the launcher may read. To seed from another profile or an unattributed harvest, the operator must specify the harvest ID. Use `pao harvests list --profile <name>` to inspect that history.

### Migration

1. Before switching, export each existing recipe's effective settings, including defaults and account overrides. Move the runtime and workdir settings above into a profile. Reuse an identical profile where lineage permits. Give distinct instructions, sources or restricted histories distinct profile names even when the model is the same. Report collisions for operator resolution and never overwrite a different profile. Record each recipe name and its destination profile name in a conversion map for the migration.
2. Rewrite spawn callers, schedules, templates and pending tasks with explicit profile names and tags. For example, a former `weekly` launch carrying `reports` becomes `pao spawn claude-opus --tag reports` when that profile contains its settings. Check migrated tags against the registry. Correct typos and register any intended new tags before activation. Review extra tags previously supplied implicitly before granting them to a task. Where automatic matching left several possible profiles or none, require an explicit choice before activation. Let active runs finish and harvest before cutover.
3. Use the conversion map once to index historical harvests by profile, including older origins recoverable by the existing generated-name rule. Preserve IDs, files, original provenance, access limits and seed links. Leave unknown origins unattributed and available to authorized operators by ID. Verify an old ID and `latest` before retiring the old configuration.
4. Validate the converted configuration and references together, then switch once. Keep a backup for rollback. Remove the recipes directory and conversion map from runtime use. Reject stale recipe references with a migration diagnostic.

## Consequences

The operator selects the model and account explicitly and can reuse a profile across different authorized tag sets. Existing tag-only producers must supply a profile. Removing recipes eliminates the extra lookup and matching rules. The number of configurations may stay the same when every workflow needs different startup settings, instructions or working files.

Operators must add new tags to the node configuration’s tags registry before using them. Rejecting an unregistered tag by name at submission catches typos that would otherwise leave a task waiting indefinitely for an eligible agent.

No launch depends on a recipe, even when it continues a harvest made before migration.
