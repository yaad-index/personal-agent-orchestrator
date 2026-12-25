package prompt

import (
	"strings"
	"unicode"
)

// inputGlyphs mark a harness's idle input line: Claude Code draws ❯, Codex ›.
// A bare ">" counts only inside a box border, as it starts quotes and shell
// prompts too often to mean an input line otherwise.
var inputGlyphs = []string{"❯", "›"}

// footerLines is how many non-blank lines a harness may draw below its input
// line (a mode line, a shortcuts hint) while the line is still the live one.
const footerLines = 6

// AtInput reports whether a pane shows a harness at its input prompt, ready
// for input, by shape and not by wording (ADR-0067's menu reading, applied to
// readiness): an input line, a cursor glyph the harness draws for its idle
// prompt, is the last such line on the pane with at most a short footer below
// it, and it is not an option of a menu. The text around it, a banner, a
// placeholder or a footer, is never read, so a harness changing its wording
// does not change the answer.
//
// The line is an input line, not a menu option, when it is bare (a glyph and
// nothing else), or ruled or boxed off from the lines around it, or no other
// line in its run starts a word in the column its own label does, as menu
// options line up under each other. A numbered option never is.
func AtInput(pane string) bool {
	lines := strings.Split(strings.ReplaceAll(pane, "\r", ""), "\n")
	at, label := -1, ""
	for i, l := range lines {
		if rest, ok := inputLine(l); ok {
			at, label = i, rest
		}
	}
	if at < 0 || startsNumbered(label) {
		return false
	}
	below := 0
	for _, l := range lines[at+1:] {
		if strings.TrimFunc(l, isSpace) == "" {
			continue
		}
		if _, ok := inputLine(l); ok {
			return false
		}
		if below++; below > footerLines {
			return false
		}
	}
	if strings.TrimFunc(label, isSpace) == "" || ruled(lines, at) {
		return true
	}
	// the column the label starts in, against the lines of its run; a second
	// cursor in the run is a menu too
	col := columnOf(lines[at])
	for i := at - 1; i >= 0 && !isBreak(lines[i]); i-- {
		if _, in := inputLine(lines[i]); in || alignedWord(lines[i], col) {
			return false
		}
	}
	for i := at + 1; i < len(lines) && !isBreak(lines[i]); i++ {
		if alignedWord(lines[i], col) {
			return false
		}
	}
	return true
}

func isSpace(r rune) bool { return unicode.IsSpace(r) || r == '\u00a0' }

// inputLine reads a line that starts at an input glyph, after any box border,
// and returns what follows the glyph.
func inputLine(line string) (string, bool) {
	s := strings.TrimFunc(line, isSpace)
	boxed := false
	if rest, ok := strings.CutPrefix(s, "│"); ok {
		s, boxed = strings.TrimFunc(rest, isSpace), true
	}
	glyphs := inputGlyphs
	if boxed {
		glyphs = append([]string{">"}, glyphs...)
	}
	for _, g := range glyphs {
		if rest, ok := strings.CutPrefix(s, g); ok {
			if rest == "" || isSpace([]rune(rest)[0]) {
				return strings.TrimFunc(strings.TrimSuffix(strings.TrimFunc(rest, isSpace), "│"), isSpace), true
			}
		}
	}
	return "", false
}

func startsNumbered(label string) bool {
	i := 0
	for i < len(label) && label[i] >= '0' && label[i] <= '9' {
		i++
	}
	return i > 0 && i < len(label) && (label[i] == '.' || label[i] == ')')
}

// isBreak reports whether a line ends a run: blank, or without a letter or
// digit (a rule, a border).
func isBreak(line string) bool { return !hasLetterOrDigit(line) }

// ruled reports whether the input line has a rule or a box edge directly
// above or below it.
func ruled(lines []string, at int) bool {
	edge := func(i int) bool {
		if i < 0 || i >= len(lines) {
			return false
		}
		s := strings.TrimFunc(lines[i], isSpace)
		return strings.HasPrefix(s, "─") || strings.HasPrefix(s, "╭") || strings.HasPrefix(s, "╰") || strings.HasPrefix(s, "━")
	}
	return edge(at-1) || edge(at+1)
}

// columnOf is the rune column the text after the line's glyph starts in.
func columnOf(line string) int {
	col := 0
	rs := []rune(line)
	for col < len(rs) && isSpace(rs[col]) {
		col++
	}
	for col < len(rs) && !isSpace(rs[col]) {
		col++
	}
	for col < len(rs) && isSpace(rs[col]) {
		col++
	}
	return col
}

// alignedWord reports whether line starts a word, a letter or digit, exactly
// at col.
func alignedWord(line string, col int) bool {
	rs := []rune(line)
	if col >= len(rs) {
		return false
	}
	for _, r := range rs[:col] {
		if !isSpace(r) {
			return false
		}
	}
	return unicode.IsLetter(rs[col]) || unicode.IsDigit(rs[col])
}
