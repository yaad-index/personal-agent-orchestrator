# ADR 0066: Inbound voice and attachments — pao fetches the media, transcribes speech, hands the agent a path

**Status:** Proposed (2026-11-29)

**Builds on:** 0045 (the voice/attachment seam, whose open points this settles), 0010 (the message model), 0009 (channels), 0019 (channel adapters and identity), 0004 (the gate), 0058 (the operator and permission channel), 0062 (standing authorization), 0065 (tags and a tool's risk). **Amends:** 0045, settling its open media points.

## Context

Inbound voice notes, photos and files are refused today: the bot adapter classifies media and refuses it with a reason rather than dropping it unseen. The seam for handling it exists but is unused (`core.Attachment{Name, MIME, Ref}`, `comm.Layer.Preprocess`). We want an agent to actually receive media — speech transcribed to text, photos and files handed over as paths it can open — across channels, without the download token or the media escaping pao's control, and without audio leaving the node unless an operator has configured where it may go.

An OpenAI-compatible, Whisper-style transcription endpoint is the speech-to-text target; which endpoint, and whether a node configures one at all, is node configuration, not a code default.

## Decision

1. **pao fetches the media; the agent never gets the download token.** Each channel adapter gains `Fetch(ctx, ref)`; for the bot adapter that is `getFile` within the channel's size cap, performed by pao. The layer's media preprocessor sees only attachment refs, never the token, which keeps the mechanism cross-platform and the credential pao's alone.

2. **Inbound media is stored on the node, outside the agent's working directory.** A fetched attachment is written to `<state_dir>/inbox/<agent>/<date>-<id>-<name>`, mode 0600, owned by pao's own user, not the agent's working directory. The size cap is the channel's own limit. Retention is `inbox_days` (default 30), swept at node start and daily. The management UI never serves it.

3. **The agent opens the media by path, and the gate's allow for a `risk: read` Read is what lets it.** The agent is handed the stored path and reads it with its Read tool, as pao's own uid. Mode-readability alone is not enough: the path is outside the working directory, so the read resolves only because pao's gate returns allow for a builtin `risk: read` Read (verified empirically on Claude Code 2.1.332, where the same read is refused with no such allow). It is fail-closed: if the gate is down, the read is blocked (0065 / the fail-closed hook). An agent whose state directory is hidden from it (a confined agent behind the egress plane) cannot open the path, so media addressed to such an agent is refused with a reason rather than handed a path it cannot read.

4. **Speech is transcribed only when a node configures an endpoint; audio never leaves the node by default.** A node sets `speech: {url, language?, secret?, max_seconds}`; `secret` is an optional bearer for an endpoint that needs one. With no `speech` configured, a voice note is refused with a reason — audio is never sent anywhere by default (the privacy default of 0045). A transcribed voice or audio file reaches the agent as `[voice note, transcribed]: <text>` plus the stored audio's path. A failed transcription is refused with a reason, never silently dropped.

5. **Photos and files reach the agent as a labelled path; a caption is the message text.** A photo arrives as `[photo: <path>] <caption>` and a file as `[file <name> (<mime>, <size>): <path>] <caption>`; the backend reads an image by its path. Video is stored as a file with no preprocessing yet. A caption travels as the message's text, under the same reader policy as any text.

6. **Media only reaches the destination agent, and every step is still the gate's.** Outsiders are rejected before any preprocessing, as today, so media is fetched and stored only for a message bound to an agent. The fetch, the transcription call and the agent's read of the path are each allowed or refused by the gate like any tool.

## What this ADR deliberately does NOT decide

Vision or description preprocessing for images and video (handed over as paths for now); which backends accept an image path (a per-backend capability); the exact `Fetch` for adapters other than the bot (the seam is defined, each adapter implements it); and a hosted endpoint's credential handling beyond the optional bearer.

## Consequences

An agent gains the ability to hear and see what it is sent, within pao's control: the download token stays pao's, the media is stored on the node with a retention sweep and is never served by the UI, and audio leaves the node only to an endpoint an operator has named. The cost is media stored on the node and a new per-adapter `Fetch`. The work lands in slices: S0, this ADR; S1, `Fetch` plus the inbox store plus photos and files delivered as paths, with voice still refused; S2, the transcription client plus `speech:` config plus voice transcribed; S3, the retention sweep plus docs.
