# ADR 0136: A task can specify its launch without a named recipe

**Status:** Proposed

**Amends** 0107 (one-off selection). Builds on 0065 (profiles), 0109 (secrets), 0113 (priority) and 0126 (triggers). Refs #896.

## Context

A task describes the work and the tags it requires. The dispatcher can use a running agent or select a named recipe for a one-off. To run a single job with particular instructions, startup and files, an operator has to install a reusable recipe and arrange for dispatch to select it. A trigger already describes the task it creates. It should be able to describe the launch just as directly.

## Decision

Add one optional `launch` mapping to the task creation request. Accept that same mapping as YAML in `pao tasks create --launch` and under `task.launch` in a trigger. The CLI takes the mapping itself as one argument. Keep task tags and the description of how to work in their existing places, repeated `--tag` and `--how` on the command, `task.tags` and `task.how` on the trigger. Neither field alone selects a launch.

```sh
pao tasks create --title Report --description 'Summarize the week.' \
  --done 'The summary is posted.' --tag reports --how 'Group by project.' \
  --launch '
account: reporting
profile:
  backend: codex
  inherit: [instructions]
  instructions: AGENTS.md
  startup: {command: codex, ready_pattern: "for shortcuts", ready_timeout: 120s}
  transcript: {format: codex}
workdir:
  files:
    AGENTS.md: "Cite the source for each entry."'
```

The same launch on a schedule looks like this.

```yaml
name: weekly-report
signal: {kind: time, weekly: "Sun 07:30"}
task:
  title: Report
  description: Summarize the week.
  done: The summary is posted.
  tags: [reports]
  how: Group by project.
  launch:
    account: reporting
    profile:
      backend: codex
      inherit: [instructions]
      instructions: AGENTS.md
      startup: {command: codex, ready_pattern: "for shortcuts", ready_timeout: 120s}
      transcript: {format: codex}
    workdir:
      files:
        AGENTS.md: "Cite the source for each entry."
```

### Resolve once per task

1. **Absent launch.** Keep automatic dispatch, including running agents, existing reasons to require a one-off, recipe matching, ranking and waiting. Existing commands, trigger definitions and named recipe files need no edits.
2. **Present launch.** Start with the recipe named by `launch.recipe`, or an empty definition if omitted. For example, `--launch '{recipe: reporter, account: reporting}'` and `task.launch: {recipe: reporter, account: reporting}` select the same base and replace only its account. A name alone uses the recipe unchanged. An unknown name is an error.
3. **Apply supplied fields.** Use the recipe spelling and defaults. Each supplied profile field replaces that field, including the whole `inherit` list, `startup` procedure or `transcript` format mapping. As in a recipe, `account` and `transcript.path` live alongside `profile`. An explicit account wins over the base account. An omitted path uses the base path or backend discovery. Replace `workdir` as a unit, with either a relative path-to-content `files` map (including instruction files) or a `git` source. Never combine two file trees. Omitted fields retain their base values. Explicit empty values replace and undergo normal validation. Reject unknown fields and incomplete results.
4. **Use one set of capability checks.** A standalone launch carries the task's tags. A named base retains its declared tags and must cover every requested tag (0107). There is no implicit union or second tag input. The owner must hold every carried tag. Keep `how` as task text distinct from the profile's instruction file and startup command.
5. **Validate and save.** Authoring a launch requires the same authority as configuring the equivalent recipe, because startup can execute commands. Task creation rights alone cannot grant it. Apply the same checks to both entry points, including backend, account, inheritance, transcript, file paths and confinement. Validate triggers when set and resolve again at each firing. A firing payload cannot edit the launch. Store the resolved definition on the created task so retries use the same inputs and later recipe edits affect only future tasks. No temporary recipe enters the catalog.

An explicit launch supplies the sole candidate for a dedicated one-off. A running agent cannot adopt the requested startup or files. Recheck current owner grants, tool reach, account eligibility and resource availability at dispatch. If temporarily ineligible, wait with the usual reason. Never substitute another recipe. The existing one-off lifecycle, gate and cleanup apply.

### Task controls

- **Secret** (`--secret`, `task.attachments.secret`) remains a configured name. Require a matching carried secret tag under 0109. Resolve credentials through the existing per-run mechanism. Never copy secret values into the launch or its snapshot.
- **Checkout** (`--checkout`, `task.attachments.checkout`) overrides only the resolved Git ref for this run. Keep the repository and directory fixed. Reject a checkout against a files workdir. Existing checkout validation and isolation apply.
- **Priority** (`--priority`, `task.priority`) keeps the node default, ordering and budget rules. Only the operator or an eligible operator-authored trigger can select an exempt priority. It bypasses only the budget gate. A recipe cannot confer priority or account access.

## Consequences

An operator can run a job once and later reuse its launch as a named recipe. Both forms reach the same validator and launcher. Tasks with explicit launches store more data, including the supplied working files. Correcting a saved launch requires creating a new task. Existing tasks and triggers without a launch continue to follow the current recipe catalog.
