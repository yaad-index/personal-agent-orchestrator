# ADR 0159: The operator can send files from the Agents page

**Status:** Implemented

## Context

Channel services cap incoming files below the size of many exports and datasets.
A single upload request would force the operator to start over after a disconnect.

## Decision

Extend the management surface (0005, 0047) with file delivery to a named agent.
Each request requires the same operator authentication and browser origin checks
as other management operations. The caption enters the session as message data.
The UI cannot fetch inbox contents. The existing operator route checks, private
inbox, confinement and retention rules (0066, 0080) apply.

The daemon constructs `internal/upload` and mounts its handler behind operator
authentication. The API supplies the authenticated caller. The package checks
that caller against the target agent from creation metadata or the saved
manifest on each operation. Only the operator is authorized. A separate user
API can reuse the package when its access policy is defined.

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

A saved notice with failed delivery returns HTTP 424. The receipt preserves
that outcome so resuming after a lost response cannot report success.
A crash after the inbox rename but before the receipt can leave a file without
a notice. The inbox sweep eventually removes it. The client starts over when
the staged file is missing, so a notice already stored may be duplicated.
