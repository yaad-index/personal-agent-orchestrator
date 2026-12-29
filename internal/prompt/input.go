package prompt

import (
	"strings"
	"unicode"
)

// footerLines is how many non-blank lines a harness may draw below its input
// line (a mode line, a shortcuts hint) while the line is still the live one.
const footerLines = 6

// AtInput reports whether a pane shows a harness at its input prompt, ready
// for input, by shape and not by wording (ADR-0067's menu reading, applied to
// readiness): an input line, starting at one of glyphs, the glyphs the
// harness's adapter declares for its idle prompt, is the last such line on the pane with at most a short footer below
// it, and it is not an option of a menu. The text around it, a banner, a
// placeholder or a footer, is never read, so a harness changing its wording
// does not change the answer.
//
// The line is not a menu option when no other line in its run starts a word in
// the column its own label does, as menu options line up under each other
// (rules and box borders aside), and has no second cursor in its run. A
// numbered option never is. A bare glyph directly under a line of text, with
// no rule around it, is a question awaiting an answer, not an idle prompt.
//
// A bare ">" counts as an input glyph only inside a box border, as it starts
// quotes and shell prompts too often to mean an input line otherwise. With no
// glyphs, only that boxed ">" is an input line.
func AtInput(pane string, glyphs []string) bool {
	lines := strings.Split(strings.ReplaceAll(pane, "\r", ""), "\n")
	at, label := -1, ""
	for i, l := range lines {
		if rest, ok := inputLine(l, glyphs); ok {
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
		if _, ok := inputLine(l, glyphs); ok {
			return false
		}
		if below++; below > footerLines {
			return false
		}
	}
	// a menu's options line up under each other, ruled or boxed or not, so
	// siblings are looked for first; box borders are blanked so they do not
	// shift the columns being compared
	flat := make([]string, len(lines))
	for i, l := range lines {
		flat[i] = unmarked(unboxed(l), glyphs)
	}
	col := columnOf(flat[at])
	for i := at - 1; i >= 0 && !isBreak(flat[i]); i-- {
		if _, in := inputLine(lines[i], glyphs); in || alignedWord(flat[i], col) {
			return false
		}
	}
	for i := at + 1; i < len(flat) && !isBreak(flat[i]); i++ {
		if alignedWord(flat[i], col) {
			return false
		}
	}
	if ruled(lines, at) || strings.TrimFunc(label, isSpace) != "" {
		return true
	}
	// a bare glyph straight under a line of text, with no rule around it, is
	// a question waiting for an answer, not an idle prompt
	return at == 0 || isBreak(flat[at-1])
}

// unmarked blanks the option mark (a bullet or a tick) that starts a line's
// label, after any cursor glyph, so a marked option and an unmarked one, padded
// to the same column, compare alike.
func unmarked(line string, glyphs []string) string {
	rs := []rune(line)
	i := 0
	for i < len(rs) && isSpace(rs[i]) {
		i++
	}
	for _, g := range append([]string{"▶", "➜", ">"}, glyphs...) {
		if gr := []rune(g); i+len(gr) < len(rs) && string(rs[i:i+len(gr)]) == g && isSpace(rs[i+len(gr)]) {
			i += len(gr)
			break
		}
	}
	for i < len(rs) && isSpace(rs[i]) {
		i++
	}
	for _, mk := range marks {
		if mr := []rune(mk); i+len(mr) < len(rs) && string(rs[i:i+len(mr)]) == mk && isSpace(rs[i+len(mr)]) {
			for j := range mr {
				rs[i+j] = ' '
			}
			break
		}
	}
	return string(rs)
}

// unboxed blanks the vertical border a box draws at either end of a line, so
// the columns of boxed and unboxed lines compare alike.
func unboxed(line string) string {
	rs := []rune(line)
	first, last := -1, -1
	for i, r := range rs {
		if !isSpace(r) {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return line
	}
	if rs[first] == '│' {
		rs[first] = ' '
	}
	if last > first && rs[last] == '│' {
		rs[last] = ' '
	}
	return string(rs)
}

func isSpace(r rune) bool { return unicode.IsSpace(r) || r == '\u00a0' }

// inputLine reads a line that starts at one of glyphs, after any box border,
// and returns what follows the glyph.
func inputLine(line string, glyphs []string) (string, bool) {
	s := strings.TrimFunc(line, isSpace)
	boxed := false
	if rest, ok := strings.CutPrefix(s, "│"); ok {
		s, boxed = strings.TrimFunc(rest, isSpace), true
	}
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
