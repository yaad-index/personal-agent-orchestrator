package backend

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// full is an adapter with every part, each telling which adapter it is.
type full struct {
	partial
	name string
}

type nameReader string

func (nameReader) Parse([]byte) ([]core.Entry, error) { return nil, nil }

type nameContext string

func (n nameContext) Format() string                        { return string(n) }
func (nameContext) Read([]byte) (core.ContextReading, bool) { return core.ContextReading{}, false }

func (f full) TranscriptFormat() string                { return f.name + "-log" }
func (f full) TranscriptReader() core.TranscriptReader { return nameReader(f.name) }
func (f full) TranscriptDir(home string, p core.Profile) string {
	return home + "/." + f.name + p.Workdir
}
func (f full) ContextReader() core.ContextReader          { return nameContext(f.name + "-log") }
func (f full) ParseHook(io.Reader) (HookCall, error)      { return HookCall{Tool: f.name}, nil }
func (f full) HookReply(allow bool, reason string) []byte { return []byte(f.name + ":" + reason) }
func (f full) KeptDirs() []string                         { return []string{"." + f.name, ".shared"} }
func (f full) Meters() map[string]Meter {
	return map[string]Meter{f.name + "-login": {Credentials: f.name == "a", New: func(string) core.AccountReader { return nil }}}
}

func TestEachPartIsReachedThroughTheTableByItsOwnName(t *testing.T) {
	tb := Table{"a": full{name: "a"}, "b": full{name: "b"}, "bare": partial{}}

	assert.Equal(t, map[string]core.TranscriptReader{"a-log": nameReader("a"), "b-log": nameReader("b")}, tb.TranscriptReaders(), "by transcript format; an adapter without the part has none")
	dirs := tb.TranscriptDirs()
	require.Len(t, dirs, 2)
	assert.Equal(t, "/h/.b/w", dirs["b-log"]("/h", core.Profile{Workdir: "/w"}))
	assert.Equal(t, map[string]core.ContextReader{"a-log": nameContext("a-log"), "b-log": nameContext("b-log")}, tb.ContextReaders(), "by the format each reads")

	assert.Equal(t, []string{"a-login", "b-login"}, tb.MeterNames())
	assert.True(t, tb.Meters()["a-login"].Credentials)
	assert.False(t, tb.Meters()["b-login"].Credentials)

	assert.Equal(t, []string{".a", ".b", ".shared"}, tb.KeptDirs(), "every backend's, each once: a working directory may have been another's")
}

func TestTheHookSpeaksTheFormatOfTheBackendItIsToldOf(t *testing.T) {
	tb := Table{"a": full{name: "a"}, "b": full{name: "b"}, "bare": partial{}}
	h, ok := tb.Hooker("b")
	require.True(t, ok)
	c, err := h.ParseHook(nil)
	require.NoError(t, err)
	assert.Equal(t, "b", c.Tool)
	_, ok = tb.Hooker("bare")
	assert.False(t, ok, "an adapter with no hook")
	_, ok = tb.Hooker("absent")
	assert.False(t, ok, "no adapter")
	_, ok = tb.Hooker("")
	assert.False(t, ok, "unnamed among several, none is guessed")

	one := Table{"a": full{name: "a"}, "bare": partial{}}
	h, ok = one.Hooker("")
	require.True(t, ok, "unnamed, the build's one backend with a hook: a hook installed before the backend was named")
	assert.Equal(t, "a:no", string(h.HookReply(false, "no")))
}

func TestTheLaunchOfAnAgentNamesItsBackendToTheHook(t *testing.T) {
	l := Launch{Hook: "'/bin/pao' hook --within=5s", Home: "/h"}
	got := l.For(core.Profile{Backend: "it's"})
	assert.Equal(t, `'/bin/pao' hook --within=5s --backend='it'\''s'`, got.Hook, "quoted as one word")
	assert.Equal(t, "/h", got.Home)
	assert.Equal(t, "'/bin/pao' hook --within=5s", l.Hook, "the node's launch is left as it was")
	assert.Empty(t, Launch{}.For(core.Profile{Backend: "a"}).Hook, "no hook, nothing to name")
}
