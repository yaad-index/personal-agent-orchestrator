package gateway

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/markdown"
)

// piece is one message as the service is sent it: the text with its formatting
// written as the service's own markup, and the same words with none, sent
// instead if the service refuses the markup.
type piece struct {
	text  string
	plain string
}

// markdownless is text shown as it is: nothing in it is read as markup.
func markdownless(text string) markdown.Doc { return markdown.Doc{Text: text} }

// compose is a message as a conversation shows it: its line (the sender's name
// before it where line puts one) and, for an agent's Markdown, the formatting
// of its words. Only the words are read as Markdown, never the name before them
// or a plain message (ADR-0050 point 2).
func (a *Adapter) compose(channel string, m core.Message, conversation string) markdown.Doc {
	line := a.line(channel, m, conversation)
	if m.Format != core.FormatMarkdown {
		return marked(m, markdownless(line))
	}
	prefix, ok := strings.CutSuffix(line, m.Text)
	if !ok {
		return marked(m, markdownless(line))
	}
	d := markdown.Render(m.Text)
	shift := utf8.RuneCountInString(prefix)
	spans := make([]markdown.Span, len(d.Spans))
	for i, s := range d.Spans {
		s.Start += shift
		s.End += shift
		spans[i] = s
	}
	return marked(m, markdown.Doc{Text: prefix + d.Text, Spans: spans})
}

// marked is d, the message m as composed, with the mark of pao's
// notice at its start bold: `(pao)(level)` (#1052). Any other message is d
// as it is.
func marked(m core.Message, d markdown.Doc) markdown.Doc {
	mark := m.BoldMark()
	if mark == "" || !strings.HasPrefix(d.Text, mark) {
		return d
	}
	bold := markdown.Span{Style: markdown.Bold, Start: 0, End: utf8.RuneCountInString(mark)}
	d.Spans = append([]markdown.Span{bold}, d.Spans...)
	return d
}

// pieces cuts a composed message into pieces the service takes: each, written
// as markup, at most limit UTF-16 code units, as the service counts. The text
// is cut at a line or word boundary where there is one; a span that crosses a
// cut is closed at the cut and opened again after it. A piece whose markup is
// too long is cut again, smaller, until every piece fits.
func pieces(d markdown.Doc, limit int) []piece {
	r := []rune(d.Text)
	var out []piece
	var cut func(from, to, size int)
	cut = func(from, to, size int) {
		for _, c := range cuts(r[from:to], size) {
			start, end := from+c[0], from+c[1]
			if strings.TrimSpace(string(r[start:end])) == "" {
				continue // the service refuses an empty message, and there is nothing to show
			}
			p := piece{text: render(r[start:end], within(d.Spans, start, end)), plain: escape(r[start:end])}
			n := units(p.text)
			if n > limit && end-start > 1 {
				cut(start, end, max(1, min(end-start-1, (end-start)*limit/n)))
				continue
			}
			if units(p.plain) > limit {
				p.plain = string(r[start:end])
			}
			out = append(out, p)
		}
	}
	cut(0, len(r), limit)
	return out
}

// within are the parts of spans that fall between start and end, counted from
// start.
func within(spans []markdown.Span, start, end int) []markdown.Span {
	var out []markdown.Span
	for _, s := range spans {
		s.Start, s.End = max(s.Start, start)-start, min(s.End, end)-start
		if s.Start < s.End {
			out = append(out, s)
		}
	}
	return out
}

// cuts are where text is cut into pieces of at most limit characters: the start
// and end of each piece, with the spaces and line breaks at a cut left out of
// both pieces.
func cuts(r []rune, limit int) [][2]int {
	blank := func(c rune) bool { return c == ' ' || c == '\n' }
	var out [][2]int
	s := 0
	for len(r)-s > limit {
		cut := s + limit
		for i := s + limit; i > s+limit/2; i-- {
			if r[i] == '\n' {
				cut = i
				break
			}
			if r[i] == ' ' && cut == s+limit {
				cut = i
			}
		}
		end := cut
		for end > s && blank(r[end-1]) {
			end--
		}
		if end == s {
			end = cut
		}
		out = append(out, [2]int{s, end})
		s = cut
		for s < len(r) && blank(r[s]) {
			s++
		}
	}
	if s < len(r) || len(out) == 0 {
		out = append(out, [2]int{s, len(r)})
	}
	return out
}

// units is the length of s as the service counts it, in UTF-16 code units.
func units(s string) int {
	n := 0
	for _, c := range s {
		n += utf16.RuneLen(c)
	}
	return n
}

// render writes text and the spans over it as the service's markup. The spans
// nest properly and code holds no other span (markdown.Doc), so each span opens
// and closes around its run. Everything outside code is escaped, so the agent's
// text can say nothing the spans did not.
func render(text []rune, spans []markdown.Span) string {
	var b strings.Builder
	var open []markdown.Span // the spans open at i, outermost first
	quoted := func() bool {
		for _, s := range open {
			if s.Style == markdown.Quote {
				return true
			}
		}
		return false
	}
	next := 0 // the next span to open; spans are sorted by start, outermost first
	for i := 0; i <= len(text); {
		for len(open) > 0 && open[len(open)-1].End == i {
			b.WriteString(closer(open[len(open)-1]))
			open = open[:len(open)-1]
		}
		if i == len(text) {
			break
		}
		code := false
		for next < len(spans) && spans[next].Start == i {
			s := spans[next]
			next++
			if s.Style == markdown.Code || s.Style == markdown.Pre {
				b.WriteString(codeOf(s, text[s.Start:s.End], quoted()))
				i = s.End
				code = true
				break
			}
			b.WriteString(opener(s))
			open = append(open, s)
		}
		if code {
			continue
		}
		c := text[i]
		switch {
		case c == '\n' && quoted():
			b.WriteString("\n> ")
		default:
			b.WriteString(escapeAt(text, i))
		}
		i++
	}
	return b.String()
}

func opener(s markdown.Span) string {
	switch s.Style {
	case markdown.Bold:
		return "**"
	case markdown.Italic:
		return "*"
	case markdown.Strike:
		return "~~"
	case markdown.Link:
		return "["
	case markdown.Quote:
		return "> "
	}
	return ""
}

func closer(s markdown.Span) string {
	switch s.Style {
	case markdown.Bold:
		return "**"
	case markdown.Italic:
		return "*"
	case markdown.Strike:
		return "~~"
	case markdown.Link:
		return "](" + linkTarget(s.URL) + ")"
	}
	return ""
}

// linkTarget is a link's address as it may stand inside the markup's
// parentheses: nothing in it can close them or end the link early.
func linkTarget(u string) string {
	return strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E").Replace(u)
}

// codeOf writes a code span or a code block. Code is written as it is, never
// escaped, so a delimiter inside it is broken up instead: a backtick in inline
// code is fenced by two, and a fence inside a block is split by an invisible
// space. A block inside a quote is quoted line by line.
func codeOf(s markdown.Span, code []rune, quoted bool) string {
	text := string(code)
	if s.Style == markdown.Code {
		switch {
		case !strings.Contains(text, "`"):
			return "`" + text + "`"
		case !strings.Contains(text, "``"):
			return "`` " + text + " ``"
		}
		return "`" + strings.ReplaceAll(text, "`", "ˋ") + "`"
	}
	text = strings.ReplaceAll(text, "```", "`\u200b``")
	block := "```" + lang(s.Lang) + "\n" + text + "\n```"
	if quoted {
		block = strings.ReplaceAll(block, "\n", "\n> ")
	}
	return block
}

// lang is a code block's language as the markup may carry it: a short word,
// or nothing.
func lang(l string) string {
	if len(l) > 20 {
		return ""
	}
	for _, c := range l {
		word := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("+#.-_", c)
		if !word {
			return ""
		}
	}
	return l
}

// escape writes text so that none of it is read as markup.
func escape(text []rune) string {
	var b strings.Builder
	for i := range text {
		b.WriteString(escapeAt(text, i))
	}
	return b.String()
}

// escapeAt is the character at i, escaped where the markup would read it: the
// characters that mark formatting, quotes, links and mentions anywhere, and
// those that start a heading or a list at the start of a line.
func escapeAt(text []rune, i int) string {
	c := text[i]
	if strings.ContainsRune("\\*_~`|<>[]", c) {
		return "\\" + string(c)
	}
	start := i == 0 || text[i-1] == '\n'
	if start && (c == '#' || c == '-' || c == '+') {
		return "\\" + string(c)
	}
	if c == '.' && i > 0 {
		j := i - 1
		for j >= 0 && text[j] >= '0' && text[j] <= '9' {
			j--
		}
		if j < i-1 && (j < 0 || text[j] == '\n') {
			return "\\."
		}
	}
	return string(c)
}
