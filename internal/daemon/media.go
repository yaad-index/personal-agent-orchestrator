package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// inboxDir is the inbox's directory in the state directory.
const inboxDir = egress.InboxDir

// storedKinds are the kinds of media kept as a file and handed to the agent by
// path; spokenKinds are transcribed as well, where the node has somewhere to
// send them (ADR-0066 point 4), and refused where it does not.
var (
	storedKinds = map[string]bool{"photo": true, "file": true, "video": true, "video note": true, "animation": true}
	spokenKinds = map[string]bool{"voice note": true, "audio file": true}
)

// transcriber says what is said in a recording.
type transcriber interface {
	Transcribe(ctx context.Context, name string, data []byte) (string, error)
}

// inbox keeps media for the agents it goes to, in a directory of pao's own
// beside its state, never in an agent's working directory: one directory per
// agent, each file readable by pao's own user alone. The agent opens a file by
// its path, as pao's gate allows its reads. Every agent of this node takes
// media, a temporary one too; a confined agent's own directory is kept in its
// sight (ADR-0080).
type inbox struct {
	dir      string
	fetchers map[string]adapter.Fetcher
	reg      *registry.Registry
	// max is the largest file this node takes (inbox_max_mb); limits are the
	// largest each provider's service hands over, where it sets one.
	max    int64
	limits map[string]int64
	now    func() time.Time
	// speech transcribes voice and audio, nil where the node has no endpoint;
	// maxSeconds is the longest recording it is sent.
	speech     transcriber
	echo       bool
	maxSeconds int
}

func newInbox(stateDir string, adapters map[string]adapter.Adapter, reg *registry.Registry, maxBytes int64) *inbox {
	f, limits := map[string]adapter.Fetcher{}, map[string]int64{}
	for name, a := range adapters {
		if fa, ok := a.(adapter.Fetcher); ok {
			f[name] = fa
		}
		if l, ok := a.(adapter.FetchLimiter); ok && l.FetchLimit() > 0 {
			limits[name] = l.FetchLimit()
		}
	}
	return &inbox{dir: filepath.Join(stateDir, inboxDir), fetchers: f, reg: reg, max: maxBytes, limits: limits, now: time.Now}
}

// inboxMax is the largest file the node takes, in bytes: its inbox_max_mb.
func inboxMax(o config.Orchestrator) int64 {
	mb := o.InboxMaxMB
	if mb <= 0 {
		mb = config.DefaultInboxMaxMB
	}
	return int64(mb) << 20
}

// limit is the largest file taken from a provider, and whose limit it is: the
// node's own, or the lower one its service hands a bot.
func (b *inbox) limit(provider string) (int64, string) {
	if l, ok := b.limits[provider]; ok && l < b.max {
		return l, "the channel hands a bot"
	}
	return b.max, "this node takes"
}

// Take implements comm.Media.
func (b *inbox) Take(ctx context.Context, in comm.MediaInbound) (comm.MediaTaken, error) {
	fetcher, ok := b.fetchers[in.Provider]
	spoken := spokenKinds[in.Kind] && b.speech != nil
	if !ok || (!storedKinds[in.Kind] && !spoken) {
		return comm.MediaTaken{}, comm.ErrNoPreprocessor
	}
	_, _, ok = b.reg.Lookup(in.Agent)
	if !ok {
		return comm.MediaTaken{}, fmt.Errorf("agent %q is not on this node", in.Agent)
	}
	most, whose := b.limit(in.Provider)
	if in.Size > most {
		return comm.MediaTaken{}, adapter.TooLarge(in.Size, most, whose)
	}
	if spoken && in.Seconds > b.maxSeconds {
		return comm.MediaTaken{}, fmt.Errorf("it is %d seconds long, more than the %d transcribed", in.Seconds, b.maxSeconds)
	}
	data, err := fetcher.Fetch(ctx, in.Attachment.Ref, most)
	if err != nil {
		return comm.MediaTaken{}, err
	}
	path, err := b.keep(in.Agent, in.Attachment.Name, data)
	if err != nil {
		return comm.MediaTaken{}, err
	}
	stored := core.Attachment{Name: in.Attachment.Name, MIME: in.Attachment.MIME, Ref: path}
	if !spoken {
		return comm.MediaTaken{Text: mediaText(in.Kind, stored, int64(len(data)), in.Caption), Attachment: stored}, nil
	}
	text, err := b.speech.Transcribe(ctx, in.Attachment.Name, data)
	if err != nil {
		// nothing is handed over, so nothing is kept
		_ = os.Remove(path)
		return comm.MediaTaken{}, fmt.Errorf("%w: %w", comm.ErrTranscription, err)
	}
	if strings.TrimSpace(text) == "" {
		text = "(nothing could be made out)"
	}
	taken := comm.MediaTaken{Text: spokenText(in.Kind, stored, text, in.Caption), Attachment: stored}
	if b.echo && in.Kind == "voice note" {
		taken.Echo = text
	}
	return taken, nil
}

// spokenText is what the agent reads in a recording's place: what was said,
// then where the recording is, then the caption sent with it.
func spokenText(kind string, a core.Attachment, said, caption string) string {
	label := "[" + kind + ", transcribed]"
	if kind != "voice note" {
		label = "[" + kind + " " + a.Name + ", transcribed]"
	}
	out := label + ": " + said + "\n(recording: " + a.Ref + ")"
	if caption = strings.TrimSpace(caption); caption != "" {
		out += "\n" + caption
	}
	return out
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// keptName is a sent file's name made safe to keep: no directory, no leading
// dot, only plain characters, and not too long.
func keptName(name string) string {
	name = unsafeName.ReplaceAllString(filepath.Base(name), "_")
	name = strings.TrimLeft(name, "._")
	if len(name) > 80 {
		name = name[len(name)-80:]
	}
	if name == "" {
		name = "file"
	}
	return name
}

// keep writes data as a new file in the agent's inbox, never over another,
// and says where.
func (b *inbox) keep(agent, name string, data []byte) (string, error) {
	dir := filepath.Join(b.dir, agent)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	var r [4]byte
	if _, err := rand.Read(r[:]); err != nil {
		return "", err
	}
	path := filepath.Join(dir, b.now().UTC().Format("20060102T150405Z")+"-"+hex.EncodeToString(r[:])+"-"+keptName(name))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// mediaText is what the agent reads in an attachment's place: what it is and
// where to open it, then the caption sent with it.
func mediaText(kind string, a core.Attachment, size int64, caption string) string {
	var head string
	if kind == "photo" {
		head = fmt.Sprintf("[photo: %s]", a.Ref)
	} else {
		head = fmt.Sprintf("[%s %s (%s, %s): %s]", kind, a.Name, a.MIME, humanSize(size), a.Ref)
	}
	if caption = strings.TrimSpace(caption); caption != "" {
		return head + "\n" + caption
	}
	return head
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// sweep removes media kept longer than keep from every agent's inbox, and an
// agent's inbox left empty. It reports how many files it removed; a file it
// cannot remove is logged and left for the next sweep.
func (b *inbox) sweep(keep time.Duration) int {
	agents, err := os.ReadDir(b.dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("inbox: could not be read for its sweep", "error", err)
		}
		return 0
	}
	cutoff := b.now().Add(-keep)
	removed := 0
	for _, a := range agents {
		if !a.IsDir() {
			continue
		}
		dir := filepath.Join(b.dir, a.Name())
		// The agent may have sorted its inbox into directories of its own
		// (ADR-0086): what is in them is swept the same, and a directory it
		// leaves empty goes. A link is never followed.
		var subdirs []string
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if p != dir {
					subdirs = append(subdirs, p)
				}
				return nil
			}
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
				return nil
			}
			if err := os.Remove(p); err != nil {
				slog.Warn("inbox: kept media could not be removed", "agent", a.Name(), "error", err)
				return nil
			}
			removed++
			return nil
		})
		if err != nil {
			slog.Warn("inbox: an agent's inbox could not be read for its sweep", "agent", a.Name(), "error", err)
		}
		for i := len(subdirs) - 1; i >= 0; i-- {
			_ = os.Remove(subdirs[i]) // only an empty one goes
		}
		// An agent that exists keeps its inbox, empty or not: a confined
		// agent sees it by the directory made at its launch, and one made
		// again later would be out of its sight (ADR-0080).
		if files, err := os.ReadDir(dir); err == nil && len(files) == 0 {
			if _, _, exists := b.reg.Lookup(a.Name()); !exists {
				_ = os.Remove(dir)
			}
		}
	}
	return removed
}

// sweepEvery sweeps at once and then every interval, until ctx ends.
func (b *inbox) sweepEvery(ctx context.Context, keep, interval time.Duration) {
	if n := b.sweep(keep); n > 0 {
		slog.Info("inbox: media past its retention removed", "files", n)
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n := b.sweep(keep); n > 0 {
				slog.Info("inbox: media past its retention removed", "files", n)
			}
		}
	}
}
