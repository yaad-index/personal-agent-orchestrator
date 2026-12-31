package upload

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// KeptName is a sent file's name made safe to keep: no directory, no leading
// dot, only plain characters, and not too long.
func KeptName(name string) string {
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

// MediaText is what the agent reads in an attachment's place: what it is and
// where to open it, then the caption sent with it.
func MediaText(kind string, a core.Attachment, size int64, caption string) string {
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
