package skills

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// The managed block's delimiters, each a line of its own (ADR-0070 point 5).
const (
	BlockBegin = "<!-- pao:skills:begin -->"
	BlockEnd   = "<!-- pao:skills:end -->"
)

// blockNote is the line under the opening delimiter.
const blockNote = "<!-- Written by pao from this agent's tags. Edits inside this block are replaced. -->"

// blockLead is the sentence the block opens with.
const blockLead = "You have these skills. When a skill's description fits the work at hand, read its file before you start."

// ErrDelimiters is an instructions file whose delimiters of a managed block
// are not one opening line followed by one closing line, or none: pao leaves
// such a file alone.
var ErrDelimiters = errors.New("the instructions file's pao delimiters are not one opening line followed by one closing line")

// Delims are the delimiters of one managed block of an instructions file,
// each a line of its own.
type Delims struct{ Begin, End string }

// skillsBlock is the skills' managed block (ADR-0070 point 5).
var skillsBlock = Delims{Begin: BlockBegin, End: BlockEnd}

// Entry is one skill as the block lists it.
type Entry struct {
	Folder      bool
	Name        string
	Description string
	// Path is where the agent finds the skill's copy, relative to its
	// working directory.
	Path string
}

// Block is the managed block listing entries, delimiters included and
// ending in a newline; "" for none.
func Block(entries []Entry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(BlockBegin + "\n" + blockNote + "\n\n" + blockLead + "\n\n")
	for _, e := range entries {
		path := e.Path
		if e.Folder {
			path += ", " + e.Name + "/"
		}
		fmt.Fprintf(&b, "- `%s` (%s): %s\n", e.Name, path, e.Description)
	}
	b.WriteString("\n" + BlockEnd + "\n")
	return b.String()
}

// Rewrite is file with its managed block made block: replaced between one
// pair of delimiters, appended after a blank line where there is none, or
// removed, with the blank line before it, where block is "". Nothing outside
// the block changes. Delimiters in any other arrangement are ErrDelimiters.
func Rewrite(file []byte, block string) ([]byte, error) {
	return RewriteIn(file, skillsBlock, block)
}

// RewriteIn is Rewrite for the managed block between d's delimiters.
func RewriteIn(file []byte, d Delims, block string) ([]byte, error) {
	lines := bytes.SplitAfter(file, []byte("\n"))
	begin, end := -1, -1
	for i, l := range lines {
		switch string(bytes.TrimRight(l, "\r\n")) {
		case d.Begin:
			if begin >= 0 {
				return nil, ErrDelimiters
			}
			begin = i
		case d.End:
			if end >= 0 || begin < 0 {
				return nil, ErrDelimiters
			}
			end = i
		}
	}
	if (begin < 0) != (end < 0) {
		return nil, ErrDelimiters
	}
	if begin < 0 {
		if block == "" {
			return file, nil
		}
		var out bytes.Buffer
		out.Write(file)
		switch {
		case len(file) == 0:
		case bytes.HasSuffix(file, []byte("\n")):
			out.WriteString("\n")
		default:
			out.WriteString("\n\n")
		}
		out.WriteString(block)
		return out.Bytes(), nil
	}
	before := bytes.Join(lines[:begin], nil)
	after := bytes.Join(lines[end+1:], nil)
	if block == "" {
		// take back the blank line pao put before the block when it added it
		if bytes.HasSuffix(before, []byte("\n\n")) {
			before = before[:len(before)-1]
		}
		return append(before, after...), nil
	}
	out := append(before, block...)
	return append(out, after...), nil
}
