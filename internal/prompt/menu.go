// Package prompt reads a menu a backend shows in its terminal, so the operator
// can answer it (ADR-0067). A pane is untrusted content: what is read from it
// is shown to the operator as text, and the keys an answer sends are derived
// from an option's position alone, never from anything the pane says.
package prompt

import (
	"strings"
	"unicode"
)

// cursors are the glyphs a menu marks its highlighted option with, each
// followed by a space. A bare ">" is not one: it starts quotes, shell prompts
// and diff lines too often to mark a menu.
var cursors = []string{"❯ ", "› ", "▶ ", "➜ "}

// marks are drawn beside an option's label and are not part of it.
var marks = []string{"✔", "✓", "●", "○", "◯", "◉"}

const (
	minOptions = 2
	maxOptions = 9
	maxLabel   = 80
)

// Menu is a list of options with a cursor on one of them.
type Menu struct {
	Options []string
	Cursor  int
}

// Parse reads the one menu a pane shows: a run of 2 to 9 lines with exactly one
// starting at a cursor glyph and a space, bounded by a blank line or a line with no letter
// or digit. ok is false unless the pane shows exactly one such run.
func Parse(pane string) (Menu, bool) {
	var found []Menu
	var run []string
	flush := func() {
		if m, ok := menuOf(run); ok {
			found = append(found, m)
		}
		run = nil
	}
	for _, line := range strings.Split(pane, "\n") {
		if !hasLetterOrDigit(line) {
			flush()
			continue
		}
		run = append(run, line)
	}
	flush()
	if len(found) != 1 {
		return Menu{}, false
	}
	return found[0], true
}

func menuOf(lines []string) (Menu, bool) {
	if len(lines) < minOptions || len(lines) > maxOptions {
		return Menu{}, false
	}
	m := Menu{Cursor: -1}
	for i, line := range lines {
		label, cursor := strip(line)
		if cursor {
			if m.Cursor >= 0 {
				return Menu{}, false
			}
			m.Cursor = i
		}
		if label == "" {
			return Menu{}, false
		}
		m.Options = append(m.Options, label)
	}
	if m.Cursor < 0 {
		return Menu{}, false
	}
	return m, true
}

// strip returns a line's label, and whether it starts at a cursor.
func strip(line string) (string, bool) {
	s := strings.TrimSpace(line)
	cursor := false
	for _, c := range cursors {
		if rest, ok := strings.CutPrefix(s, c); ok {
			s, cursor = strings.TrimSpace(rest), true
			break
		}
	}
	for _, mk := range marks {
		if rest, ok := strings.CutPrefix(s, mk); ok {
			s = strings.TrimSpace(rest)
			break
		}
	}
	if r := []rune(s); len(r) > maxLabel {
		s = string(r[:maxLabel-1]) + "…"
	}
	return s, cursor
}

func hasLetterOrDigit(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
}

// Keys are the keys that choose option i: the cursor moved to it, then Enter.
// They depend on positions alone.
func (m Menu) Keys(i int) []string {
	if i < 0 || i >= len(m.Options) {
		return nil
	}
	step, n := "Down", i-m.Cursor
	if n < 0 {
		step, n = "Up", -n
	}
	keys := make([]string, 0, n+1)
	for range n {
		keys = append(keys, step)
	}
	return append(keys, "Enter")
}

// Same reports whether two reads show the same menu with the cursor in the same
// place, so an answer chosen on one may be sent to the other.
func (m Menu) Same(o Menu) bool {
	if m.Cursor != o.Cursor || len(m.Options) != len(o.Options) {
		return false
	}
	for i := range m.Options {
		if m.Options[i] != o.Options[i] {
			return false
		}
	}
	return true
}
