# ADR 0132: Budget exceptions follow task priority and harvest files stay fixed

**Status:** Implemented

**On acceptance, supersedes** 0108 and the editing provisions of 0095. Builds on 0035, 0089 and 0113. Refs #800.

## Context

The operator can already let a task proceed when the budget reader fails by choosing an exempt priority. An account override also releases unrelated work. Harvest editing gives a seed different contents depending on when the agent starts.

## Decision

A budget fault holds gated tasks. The operator can choose an exempt priority for a task under ADR-0113. Exemption also permits spending past a readable limit. Remove the account override, its timer and its saved state from the decision.

A harvest keeps the files and label it has when stored. The operator can inspect, download, seed from or delete a whole harvest. Older manifests retain their labels and change history. The seed note still describes prior edits and the seed parent is still recorded.

Recipe files are installed by the operator. Recipe workdir checkout remains available.

## Consequences

Remove any budget.override_for setting before upgrading. Existing override files have no effect. To revise a harvest, launch from it and collect the resulting work as a new harvest.

Before upgrading older installations, use pao 0.22.0 to convert legacy configuration. The new build removes the migration command. Strict YAML validation still rejects unknown keys, including governor and command_grants. The startup check for unexpected tool access remains in place.
