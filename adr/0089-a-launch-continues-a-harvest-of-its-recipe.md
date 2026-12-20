# ADR 0089: A launch continues a harvest of its recipe

**Status:** Implemented, amended by ADR-0095, ADR-0096

**Builds on:** 0006, 0065, 0068, 0070. **Amends:** 0006 point 2 (a temporary agent's working directory is made from its recipe's source, or from a harvest of its recipe's lineage). **Supersedes:** nothing.

## Context

ADR-0006 point 4 harvests a temporary agent's working directory when it is killed: a copy of every file, kept until the operator deletes it. A harvest can be listed and read, file by file, but nothing feeds it forward. Every launch starts from its recipe's source, so a run of a recipe begins where the recipe does, not where the last run of it ended. Work collected that no run can build on is, in practice, lost.

A harvest records the agent it came from and its tags, not its recipe, so nothing could tell which harvests belong to a recipe.

## Decision

1. **A harvest records the recipe its agent was spawned from.**
   - A recipe's lineage is the harvests that record it.
   - A harvest from before harvests recorded a recipe belongs to the lineage when its agent has a name pao generated from the recipe: the recipe's name, a dash and six hex digits.
   - A harvest a restart left (ADR-0084) records no recipe, since the record of it went with the process that spawned it.

2. **A launch may be seeded from a harvest of its recipe's lineage. Without a seed it starts fresh, as before.**
   - The seed is a harvest's id, or `latest`, the newest complete harvest of the lineage that the launcher may read.
   - The seed is given as `pao spawn --seed`, `/pao spawn ... --seed`, the `seed` of the `spawn_agent` tool, or the UI's launch form.
   - The form lists the lineage, newest first, chooses the latest complete harvest, and offers a fresh directory as the other choice.
   - A task's one-off is never seeded.

3. **The harvest becomes the working directory, in place of the recipe's source.**
   - It is the working directory the earlier run left, every file of it with its mode, `.git` included. The new run continues it as it is.
   - The recipe's git clone or pushed files are not made: a git working directory can pull from its remote, and a change to a recipe's pushed files reaches the next fresh launch.
   - pao writes it itself, into a new directory, through a root opened on that directory, so nothing lands outside it. A link in the store is not followed.

4. **The agent is told what it continues.**
   - pao writes a managed block into the agent's instructions file (ADR-0070 point 3), between `pao:seed` delimiters, naming the harvest, the agent it came from and when.
   - A later seeded launch replaces the block; what the agent wrote in the file itself is kept.
   - A recipe whose template names no instructions file can't tell its agent, so its launch is not seeded: it is refused.

5. **A seed is the launcher's to read.**
   - A harvest the launcher may not read is not found, as a read of it is not (ADR-0006 point 4), and `latest` passes over it.
   - An agent's seeded launch puts the harvest's id to the gate with the rest of the spawn.
   - An incomplete harvest, and one not of the recipe's lineage, are refused.
   - A seed is not carried to another node: a harvest is the node's own.

## Consequences

- A recipe's runs can carry their work forward: kill, then launch again from the latest harvest, and the new agent starts where the last one stopped and knows it.
- A seeded agent's working directory may hold the last run's transcript, where a recipe keeps it in the working directory. Its follower reads from where the file ends, so the last run's words are not said again.
- Nothing about a harvest changes: it is still kept until the operator deletes it, and seeding copies it, never moves it.
- `pao harvests list --recipe <name>`, and the node's `GET /v1/recipes/{name}/harvests`, list a recipe's lineage.
