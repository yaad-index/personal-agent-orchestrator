# ADR 0159: The operator can send files from the Agents page

**Status:** Proposed

## Context

Channel services cap incoming files below the size of many exports and datasets.
A single upload request would force the operator to start over after a disconnect.

## Decision

Extend the management surface (0005, 0047) with file delivery to a named agent.
Each request requires the same operator authentication and browser origin checks
as other management operations. The caption enters the session as message data.
The UI cannot fetch inbox contents. The existing operator route checks, private
inbox, confinement and retention rules (0066, 0080) apply.

Use tus creation, checksum and termination with a declared length and SHA-256
file digest. Check a separate node limit and available storage before accepting
data. Stream into private staging on the state filesystem. Persist each verified
offset before acknowledging it. Publish only after verifying the complete file,
then send the channel attachment notice. Record refusals in Rejected.

## Consequences

The browser reads each file once to hash it before transfer. Resumption requires
the same file and caption. Staging uses disk until completion, cancellation or
the hourly sweep after 24 hours of inactivity. The space check is a snapshot,
so concurrent writes can still exhaust the volume.

Uploads sharing the first ID byte serialize through the entire request, including
the final full-file hash and agent launch. This bounds lock memory at the cost
of occasional waits even for HEAD. If delivery fails after the notice is stored,
the browser reports the error and the inbox retains the referenced file.
