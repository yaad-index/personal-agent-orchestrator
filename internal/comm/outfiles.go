package comm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
)

// SetOutboundFiles gives the layer what an agent may send its user and how
// large, per platform and per kind (ADR-0118 point 7). Unset, the defaults
// hold. Call it before the layer starts receiving.
func (l *Layer) SetOutboundFiles(f config.OutboundFiles) { l.files = f }

// FileLimit is the largest file of kind sent on channel, in bytes, and whose
// limit it is: the node's for the channel's provider, or the lower one the
// channel itself carries. A channel that cannot carry a file has none: 0 and
// false.
func (l *Layer) FileLimit(channel, kind string) (max int64, whose string, ok bool) {
	c, ok := l.fileChannel(channel)
	if !ok {
		return 0, "", false
	}
	node := int64(l.files.MB(l.providerOf(channel), kind)) << 20
	if own := c.FileLimit(kind); own < node {
		return own, "this channel carries", true
	}
	return node, "this node sends", true
}

// fileChannel is the channel named, where it can carry a file (ADR-0118 point
// 8).
func (l *Layer) fileChannel(name string) (FileChannel, bool) {
	for _, c := range l.channels {
		if c.Name() == name {
			fc, ok := c.(FileChannel)
			return fc, ok
		}
	}
	return nil, false
}

// fileFits refuses a file of size bytes and kind that is larger than channel
// sends, naming the limit and whose it is. On a channel that cannot carry a
// file it refuses nothing: the channel says so itself.
func (l *Layer) fileFits(channel, kind string, size int) error {
	max, whose, ok := l.FileLimit(channel, kind)
	if !ok || int64(size) <= max {
		return nil
	}
	return fmt.Errorf("it is %s, more than the %s %s", megabytes(int64(size), true), megabytes(max, false), whose)
}

// megabytes is a size in megabytes, to one place, or in bytes below one
// megabyte. A size rounded up never reads as the limit it passes.
func megabytes(n int64, up bool) string {
	switch {
	case n < 1<<20:
		return fmt.Sprintf("%d bytes", n)
	case !up && n%(1<<20) == 0:
		return fmt.Sprintf("%d MB", n>>20)
	case up:
		return fmt.Sprintf("%.1f MB", math.Ceil(float64(n)*10/(1<<20))/10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// FilesPerCall is how many files one send takes.
func (l *Layer) FilesPerCall() int {
	if l.files.MaxPerCall > 0 {
		return l.files.MaxPerCall
	}
	return config.DefaultFilesPerCall
}

// SendFiles sends an agent's files to its user, with text as their caption
// (ADR-0118), and returns where they went, named as the operator names a
// conversation. The user is always the agent's own (point 2), and the files
// go to one place, the first of point 3's that can carry them (point 8). A
// file of a type the node does not send, or larger than the place takes even
// as a document, refuses the whole send before anything is uploaded (point 7).
// Nothing is queued or tried again. The send is stored in the agent's scope
// with each file's name, type and size; pao keeps no copy of a file (point
// 10).
func (l *Layer) SendFiles(ctx context.Context, agent, text string, files []outfile.File) (string, error) {
	switch {
	case len(files) == 0:
		return "", errors.New("no file to send")
	case len(files) > l.FilesPerCall():
		return "", fmt.Errorf("%d files, more than the %d one send takes", len(files), l.FilesPerCall())
	}
	for _, f := range files {
		if !l.files.Allows(f.Type) {
			return "", fmt.Errorf("%s: it is %s, which this node does not send", f.Name, f.Type)
		}
	}
	user := l.userOf(agent)
	if user == "" {
		return "", fmt.Errorf("agent %q has no user to send a file to", agent)
	}
	m := core.Message{Sender: agent, Kind: core.MessageContent, Format: core.FormatMarkdown, Text: text}
	at, ok := l.filePlace(agent, user, m)
	if !ok {
		return "", fmt.Errorf("agent %q: its user %s has no conversation pao can send a file to", agent, user)
	}
	sized := make([]outfile.File, len(files))
	for i, f := range files {
		var err error
		if sized[i], err = l.fit(at.channel, f); err != nil {
			return "", fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	fc, _ := l.fileChannel(at.channel)
	if err := fc.SendFiles(ctx, at.conversation, m, sized); err != nil {
		return "", fmt.Errorf("channel %q: %w", at.channel, err)
	}
	where := l.placeName(at)
	if _, err := l.store.Add(sentRecord(m, where, files), agent); err != nil {
		slog.Warn("files were sent but not recorded", "agent", agent, "error", err)
	}
	return where, nil
}

// fit is f as it is sent on channel: as its own kind within that kind's limit,
// as a document past it, or refused past a document's limit too, with the
// limit and whose it is.
func (l *Layer) fit(channel string, f outfile.File) (outfile.File, error) {
	size := int64(len(f.Data))
	// should the channel not take it as its kind, it goes as a document only
	// within the document limit in effect here
	f.DocumentLimit, _, _ = l.FileLimit(channel, config.FileKindDocument)
	if max, _, _ := l.FileLimit(channel, f.Kind); size <= max {
		return f, nil
	}
	f.Kind = config.FileKindDocument
	return f, l.fileFits(channel, f.Kind, len(f.Data))
}

// sentRecord is the record of a send in the agent's scope: where the files
// went, each by name, type and size, then the text sent with them.
func sentRecord(m core.Message, where string, files []outfile.File) core.Message {
	var b strings.Builder
	fmt.Fprintf(&b, "[sent to %s:", where)
	for i, f := range files {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, " %s (%s, %s)", f.Name, f.Type, megabytes(int64(len(f.Data)), true))
	}
	b.WriteString("]")
	if m.Text != "" {
		b.WriteString("\n" + m.Text)
	}
	m.Text = b.String()
	return m
}

// filePlace is where an agent's files go (ADR-0118 point 3): the first of the
// turn's conversation, the channel bound to the agent, its first standing
// binding, and the user's own channel, that is a conversation of the user's,
// that every reader of may see m, and whose channel can carry a file.
func (l *Layer) filePlace(agent, user string, m core.Message) (origin, bool) {
	l.mu.RLock()
	only, bound := l.bound[agent]
	t, hasOrigin := l.origins[agent]
	l.mu.RUnlock()
	var places []origin
	if hasOrigin {
		places = append(places, t.at)
	}
	if bound {
		places = append(places, l.ownConversation(user, only, true)...)
	}
	for _, b := range l.bindingsOf(agent, StreamStdout) {
		ats, _ := l.lookup(b.To)
		for _, at := range ats {
			if at.conversation == "" {
				// A channel bound as a whole is its one conversation.
				places = append(places, l.ownConversation(user, at.channel, true)...)
				continue
			}
			places = append(places, at)
		}
	}
	if ch, set, ok := l.Reaches(user); ok {
		places = append(places, l.ownConversation(user, ch, set)...)
	}
	for _, at := range places {
		if l.mayCarryFiles(user, at, m) {
			return at, true
		}
	}
	return origin{}, false
}

// ownConversation is the conversation of channel ch that pao sends user a
// file in: the channel's group where they chose it, as by binding the agent
// to it or setting it as theirs, else their private conversation on the
// channel's platform. Whether the channel is theirs is mayCarryFiles's to say.
func (l *Layer) ownConversation(user, ch string, chosen bool) []origin {
	if s := l.scopes[ch]; s.Conversation != "" && chosen {
		return []origin{{channel: ch, conversation: s.Conversation}}
	}
	var out []origin
	for _, sender := range l.identity.Senders(user, l.providerOf(ch)) {
		out = append(out, origin{channel: ch, conversation: sender})
	}
	return out
}

// mayCarryFiles reports whether at is a place for user's files: on a channel
// of the user's that is not a log channel and can carry a file, in the user's
// own private conversation or a group every reader of may see m.
func (l *Layer) mayCarryFiles(user string, at origin, m core.Message) bool {
	if !l.ownChannel(user, at.channel) || at.conversation == "" {
		return false
	}
	if _, ok := l.fileChannel(at.channel); !ok {
		return false
	}
	if _, isGroup := l.group(at.channel, at.conversation); isGroup {
		return l.originMay(at, m)
	}
	subject, ok := l.identity.Resolve(l.providerOf(at.channel), at.conversation)
	return ok && subject == user
}

// placeName names where files went as the operator names a destination: a
// person's private conversation on a channel, or a group, with its channel.
func (l *Layer) placeName(at origin) string {
	if g, ok := l.group(at.channel, at.conversation); ok {
		return "group:" + g.Name + "@" + at.channel
	}
	return l.conversationName(at)
}
