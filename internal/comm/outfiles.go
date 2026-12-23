package comm

import (
	"fmt"
	"math"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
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
