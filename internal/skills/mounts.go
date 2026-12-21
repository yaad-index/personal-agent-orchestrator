package skills

import (
	"fmt"
	"strings"
)

// mountsBlock is the managed block listing an agent's mounted folders
// (ADR-0121 point 5), beside the skills' block.
var mountsBlock = Delims{Begin: "<!-- pao:mounts:begin -->", End: "<!-- pao:mounts:end -->"}

// mountsLead is the sentence the mounts block opens with.
const mountsLead = "These folders are mounted in your working directory by your tags. Reach them only at these paths, relative to your working directory: they are not at any other path."

// MountEntry is one mounted folder as the block lists it.
type MountEntry struct {
	// Path is where the folder is, relative to the working directory.
	Path       string
	Write      bool
	Concurrent bool
}

// MountsBlock is the managed block listing ms and the memory folder (relative
// to the working directory, "" for none), delimiters included and ending in a
// newline; "" when there are no mounts.
func MountsBlock(ms []MountEntry, memory string) string {
	if len(ms) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(mountsBlock.Begin + "\n" + blockNote + "\n\n" + mountsLead + "\n\n")
	for _, m := range ms {
		mode := "read-only"
		switch {
		case m.Write && m.Concurrent:
			mode = "read-write, shared: other agents may write it at the same time"
		case m.Write:
			mode = "read-write"
		}
		fmt.Fprintf(&b, "- `%s/`: %s\n", m.Path, mode)
	}
	if memory != "" {
		fmt.Fprintf(&b, "\nYour memory is kept in `%s/`, inside a mounted folder, so it outlives this working directory.\n", memory)
	}
	b.WriteString("\n" + mountsBlock.End + "\n")
	return b.String()
}

// WriteMounts makes the mounts block of workdir's instructions file (relative
// to workdir) block, as WriteBlock does. It reports whether it wrote.
func WriteMounts(workdir, instructions, block string) (bool, error) {
	return WriteBlock(workdir, instructions, mountsBlock, block)
}
