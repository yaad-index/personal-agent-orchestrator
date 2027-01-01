# ADR 0154: Blocked tasks release their agents

**Status:** Implemented

Amends ADR-0036 point 4 and ADR-0072 points 2 and 3. Refs #1077.

## Context

Waiting for an owner decision can outlast the silence timeout. Holding an
assignment meanwhile ties up a worker and its folders and can cause another
worker to repeat the same work.

## Decision

A blocked report ends the assignment. Warn the owner once and show the
question in Needs attention. A standing agent stays available. Harvest and
remove a one-off as on completion. Keep its identity for cleanup until removal
succeeds, even if an answer arrives first.

A blocked task remains active for deduplication but consumes no attempts.
An authorized comment or edit reopens it, as does operator resume or retry.
Existing access and acceptance checks apply. Include the retained log as
quoted history in subsequent briefs so another worker can continue.

## Consequences

The reporter must include the question in the blocking report. Later reports
from that assignment are refused. Dismissal acknowledges the warning and
leaves the task waiting.
