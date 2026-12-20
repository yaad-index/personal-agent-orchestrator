# ADR 0066: Inbound voice and attachments — pao fetches the media, transcribes speech, hands the agent a path

**Status:** Implemented, amended by ADR-0080

**Builds on:** 0045 (the voice/attachment seam, whose open points this settles), 0010 (the message model), 0009 (channels), 0019 (channel adapters and identity), 0004 (the gate), 0058 (the operator and permission channel), 0062 (standing authorization), 0065 (tags and a tool's risk). **Amends:** 0045, settling its open media points.

## Context

Inbound voice notes, photos and files are refused today: the bot adapter classifies media and refuses it with a reason rather than dropping it unseen. The seam for handling it exists but is unused (`core.Attachment{Name, MIME, Ref}`, `comm.Layer.Preprocess`). We want an agent to actually receive media — speech transcribed to text, photos and files handed over as paths it can open — across channels, without the download token or the media escaping pao's control, and without audio leaving the node unless an operator has configured where it may go.

An OpenAI-compatible, Whisper-style transcription endpoint is the speech-to-text target; which endpoint, and whether a node configures one at all, is node configuration, not a code default.

## Decision

1. **pao fetches the media; the agent never gets the download token.** Each channel adapter gains `Fetch(ctx, ref)`; for the bot adapter that is `getFile` within the channel's size cap, performed by pao. The layer's media preprocessor sees only attachment refs, never the token, which keeps the mechanism cross-platform and the credential pao's alone.

2. **Inbound media is stored on the node, outside the agent's working directory.** A fetched attachment is written under `<state_dir>/inbox/<agent>/`, mode 0600, owned by pao's own user, not the agent's working directory. The on-disk name is `<time>-<random>-<sanitized name>`: the sender-supplied filename (`core.Attachment.Name`) is never used raw but reduced to a safe base name (a restricted character set, base name only, leading dots trimmed), so it cannot contain `/` or `..` and a crafted filename cannot make the write escape `inbox/<agent>/`; the extension is kept so the backend recognizes an image. A random component (a message id is not unique across providers) with `O_EXCL` keeps names from colliding. The size cap is the channel's own limit. Retention is `inbox_days` (default 30), swept at node start and daily. The management UI never serves it.

3. **The agent opens the media by path, and the gate's allow for a `risk: read` Read is what lets it.** The agent is handed the stored path and reads it with its Read tool, as pao's own uid. Mode-readability alone is not enough: the path is outside the working directory, so the read resolves only because pao's gate returns allow for a builtin `risk: read` Read (verified empirically on Claude Code 2.1.332, where the same read is refused with no such allow). It is fail-closed: if the gate hook is missing or times out, the call is blocked (the fail-closed gate hook). Media goes only to a configured agent of this node; a temporary agent may run where pao's state is hidden from it, so media for a temporary agent is refused with a reason rather than handed a path it cannot read. (Narrowing that to only the genuinely confined temporary agents can come later.)

4. **Speech is transcribed only when a node configures an endpoint; audio never leaves the node by default.** A node sets `speech: {url, language?, secret?, max_seconds}`; `secret` is an optional bearer for an endpoint that needs one. With no `speech` configured, a voice note is refused with a reason — audio is never sent anywhere by default (the privacy default of 0045). A transcribed voice or audio file reaches the agent as `[voice note, transcribed]: <text>` plus the stored audio's path. A failed transcription is refused with a reason, never silently dropped.

5. **Photos and files reach the agent as a labelled path on its own line; a caption is data, never a control input.** A photo arrives as `[photo: <path>]` with the caption on the next line, and a file as `[file <name> (<mime>, <size>): <path>]` likewise; the backend reads an image by its path. Putting the caption on its following line keeps a caption that begins with `[` from reading as part of the label. Video is stored as a file with no preprocessing yet. A caption travels as the message's text under the same reader policy as any text, and is never read as a command, an address or a registration.

6. **The fetch and the transcription are pao's own operations; only the agent's read is the gate's.** The fetch and the transcription call are made by the daemon with pao's own credentials; they are not tool calls and do not pass through the gate. What bounds them is earlier: only an admitted sender's media, bound to one agent, is fetched (the layer's admission check, since outsiders are rejected before any preprocessing), and audio goes only to a `speech:` endpoint the operator configured. The one step the gate decides is the agent's Read of the stored path.

## What this ADR deliberately does NOT decide

Vision or description preprocessing for images and video (handed over as paths for now); which backends accept an image path (a per-backend capability); the exact `Fetch` for adapters other than the bot (the seam is defined, each adapter implements it); and a hosted endpoint's credential handling beyond the optional bearer.

## Consequences

An agent gains the ability to hear and see what it is sent, within pao's control: the download token stays pao's, the media is stored on the node with a retention sweep and is never served by the UI, and audio leaves the node only to an endpoint an operator has named. The cost is media stored on the node and a new per-adapter `Fetch`. The work lands in slices: S0, this ADR; S1, `Fetch` plus the inbox store plus photos and files delivered as paths, with voice still refused; S2, the transcription client plus `speech:` config plus voice transcribed; S3, the retention sweep plus docs.
