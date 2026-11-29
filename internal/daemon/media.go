package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// maxMedia is the largest attachment pao takes: what the chat service's bot
// interface hands over at most.
const maxMedia = 20 << 20

// storedKinds are the kinds of media kept as a file and handed to the agent by
// path. A voice note or an audio file waits for a transcription to be set up,
// and is refused until then (ADR-0045 point 5).
var storedKinds = map[string]bool{"photo": true, "file": true, "video": true, "video note": true, "animation": true}

// inbox keeps media for the agents it goes to, in a directory of pao's own
// beside its state, never in an agent's working directory: one directory per
// agent, each file readable by pao's own user alone. The agent opens a file by
// its path, as pao's gate allows its reads.
type inbox struct {
	dir      string
	fetchers map[string]adapter.Fetcher
	reg      *registry.Registry
	max      int64
	now      func() time.Time
}

func newInbox(stateDir string, adapters map[string]adapter.Adapter, reg *registry.Registry) *inbox {
	f := map[string]adapter.Fetcher{}
	for name, a := range adapters {
		if fa, ok := a.(adapter.Fetcher); ok {
			f[name] = fa
		}
	}
	return &inbox{dir: filepath.Join(stateDir, "inbox"), fetchers: f, reg: reg, max: maxMedia, now: time.Now}
}

// Take implements comm.Media.
func (b *inbox) Take(ctx context.Context, in comm.MediaInbound) (comm.MediaTaken, error) {
	fetcher, ok := b.fetchers[in.Provider]
	if !ok || !storedKinds[in.Kind] {
		return comm.MediaTaken{}, comm.ErrNoPreprocessor
	}
	p, _, ok := b.reg.Lookup(in.Agent)
	if !ok || p.Node != "" {
		return comm.MediaTaken{}, fmt.Errorf("agent %q is not on this node", in.Agent)
	}
	if _, temp := b.reg.TempOf(in.Agent); temp {
		// a temporary agent may run behind the egress plane, where pao's state,
		// the inbox with it, is out of its sight
		return comm.MediaTaken{}, errors.New("media goes only to a configured agent, and this is a temporary one")
	}
	if in.Size > b.max {
		return comm.MediaTaken{}, fmt.Errorf("it is %d MB, more than the %d MB taken", in.Size>>20, b.max>>20)
	}
	data, err := fetcher.Fetch(ctx, in.Attachment.Ref, b.max)
	if err != nil {
		return comm.MediaTaken{}, err
	}
	path, err := b.keep(in.Agent, in.Attachment.Name, data)
	if err != nil {
		return comm.MediaTaken{}, err
	}
	stored := core.Attachment{Name: in.Attachment.Name, MIME: in.Attachment.MIME, Ref: path}
	return comm.MediaTaken{Text: mediaText(in.Kind, stored, int64(len(data)), in.Caption), Attachment: stored}, nil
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
