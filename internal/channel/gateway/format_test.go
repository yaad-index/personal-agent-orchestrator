package gateway

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/markdown"
)

// md is src rendered as markup in one piece.
func md(t *testing.T, src string) string {
	t.Helper()
	ps := pieces(markdown.Render(src), DefaultMessageLimit)
	require.Len(t, ps, 1)
	return ps[0].text
}

func TestAgentMarkdownIsWrittenAsTheServicesMarkup(t *testing.T) {
	for src, want := range map[string]string{
		"**bold** and *it* and ~~gone~~":      "**bold** and *it* and ~~gone~~",
		"***both***":                          "***both***",
		"run `go test` now":                   "run `go test` now",
		"a `` b`c `` d":                       "a `` b`c `` d",
		"a ``` x``y ``` d":                    "a `xˋˋy` d",
		"[the docs](https://x.example/a_(b))": "[the docs](https://x.example/a_%28b%29)",
		"> quoted\n> still":                   "> quoted\n> still",
		"```go\nfmt.Println(\"*\")\n```":      "```go\nfmt.Println(\"*\")\n```",
		"```\na\n```\n\nafter":                "```\na\n```\n\nafter",
		"> ```\n> code\n> ```":                "> ```\n> code\n> ```",
	} {
		assert.Equal(t, want, md(t, src), src)
	}
}

func TestACodeBlockCannotEndItselfEarlyOrCarryAStrangeLanguage(t *testing.T) {
	d := markdown.Doc{Text: "x```y", Spans: []markdown.Span{{Style: markdown.Pre, Start: 0, End: 5, Lang: "go;rm"}}}
	assert.Equal(t, "```\nx`\u200b``y\n```", pieces(d, DefaultMessageLimit)[0].text)
	d.Spans[0].Lang = "c++"
	assert.Equal(t, "```c++\nx`\u200b``y\n```", pieces(d, DefaultMessageLimit)[0].text)
}

func TestTextIsEscapedSoItSaysNothingTheSpansDidNot(t *testing.T) {
	for in, want := range map[string]string{
		`a*b_c~d|e\f`:           `a\*b\_c\~d\|e\\f`,
		"<@123> and `x`":        "\\<@123\\> and \\`x\\`",
		"[not](a link)":         `\[not\](a link)`,
		"# head\n- item\n+ it":  "\\# head\n\\- item\n\\+ it",
		"a - b # c + d":         "a - b # c + d",
		"1. one\n12. two\nv1.2": "1\\. one\n12\\. two\nv1.2",
		"> not a quote":         `\> not a quote`,
	} {
		assert.Equal(t, want, escape([]rune(in)), in)
	}
}

func TestAPlainMessageIsShownAsItIs(t *testing.T) {
	ps := pieces(markdownless("**not bold**"), DefaultMessageLimit)
	require.Len(t, ps, 1)
	assert.Equal(t, `\*\*not bold\*\*`, ps[0].text)
	assert.Equal(t, ps[0].text, ps[0].plain)
}

func TestASpanCrossingACutIsOpenedAgainAfterIt(t *testing.T) {
	d := markdown.Render("**" + strings.TrimSpace(strings.Repeat("word ", 60)) + "**")
	ps := pieces(d, 120)
	require.Greater(t, len(ps), 1)
	for _, p := range ps {
		assert.True(t, strings.HasPrefix(p.text, "**") && strings.HasSuffix(p.text, "**"), p.text)
		assert.LessOrEqual(t, units(p.text), 120)
		assert.NotContains(t, p.plain, "*")
	}
}

func TestMarkupThatGrowsPastTheLimitIsCutSmaller(t *testing.T) {
	// Every character is escaped, so the markup is twice the text.
	ps := pieces(markdownless(strings.Repeat("*", 450)), 200)
	total := 0
	for _, p := range ps {
		assert.LessOrEqual(t, units(p.text), 200)
		total += strings.Count(p.text, `\*`)
	}
	assert.Equal(t, 450, total, "nothing is lost")
}

func TestTheLimitIsCountedAsTheServiceCounts(t *testing.T) {
	ps := pieces(markdownless(strings.Repeat("😀", 150)), 100)
	for _, p := range ps {
		assert.LessOrEqual(t, units(p.text), 100)
	}
	assert.Equal(t, 2, units("😀"))
}

func TestNothingIsSentForBlankText(t *testing.T) {
	assert.Empty(t, pieces(markdownless(""), 100))
	assert.Empty(t, pieces(markdownless(" \n "), 100))
}

func TestANoticesMarkIsBoldAtEachLevelAndNothingIsEscaped(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300"}
	a := start(t, s, h)
	f := a.Channels()[0].(*Face)
	levels := []core.NoticeLevel{core.NoticeInfo, core.NoticeWarn, core.NoticeError}
	for _, level := range levels {
		m := core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Text: "(automated-notification) Task t-1: failed.", Notice: &core.Notice{Level: level}}
		_, err := f.SendNative(context.Background(), m)
		require.NoError(t, err)
	}
	_, err := f.SendNative(context.Background(), core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Text: "may bee run Bash?"})
	require.NoError(t, err)
	err = a.Announce(context.Background(), "300", "registered.")
	require.NoError(t, err)
	posts := s.sentEventually(t, len(levels)+2)
	for i, level := range levels {
		assert.Equal(t, "**(pao)("+level.String()+")**: (automated-notification) Task t-1: failed.", posts[i].content(), "the mark bold, the rest plain")
	}
	assert.Equal(t, "(pao): may bee run Bash?", posts[len(levels)].content(), "no level and nothing bold on a message that is no notice")
	assert.Equal(t, "(pao): registered.", posts[len(levels)+1].content())
	for _, p := range posts {
		assert.NotContains(t, p.content(), `\`, "no escaping backslash in what pao marks: %q", p.content())
	}
}
