package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// onlyTag lets the operator reach the agents carrying tag, and nothing else.
type onlyTag string

func (o onlyTag) Allow(s access.Subject, _ access.Action, r access.Resource) bool {
	if s.Kind != access.KindOperator {
		return false
	}
	for _, t := range r.Tags {
		if t == string(o) {
			return true
		}
	}
	return false
}

func workdirWith(t *testing.T, files map[string]string) string {
	t.Helper()
	wd := t.TempDir()
	for p, body := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(wd, p)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(wd, p), []byte(body), 0o644))
	}
	return wd
}

func TestTheFileCommandReadsOnlyWhatTheOperatorMayHave(t *testing.T) {
	vault := workdirWith(t, map[string]string{"notes/a.md": "note", ".git/config": "secret"})
	other := workdirWith(t, map[string]string{"notes/a.md": "other's note"})
	profiles := map[string]core.Profile{
		"vault": {Name: "vault", Tags: []string{"home"}, Workdir: vault},
		"other": {Name: "other", Tags: []string{"elsewhere"}, Workdir: other},
	}
	c := chatapi.Features{AgentFeature: agentops.Service{KeptDirs: compiledBackends().keptDirs, Reach: reach.Agents{Auth: onlyTag("home"), Lookup: func(n string) (core.Profile, core.State, bool) {
		p, ok := profiles[n]
		return p, core.Running, ok
	}}}}

	f, err := c.File(context.Background(), chatapi.By{Person: "alice", Operator: true}, "vault", "notes/a.md")
	require.NoError(t, err)
	assert.Equal(t, "a.md", f.Name)
	assert.Equal(t, "note", string(f.Data))

	refusal := func(agent, path string) string {
		_, err := c.File(context.Background(), chatapi.By{Person: "alice", Operator: true}, agent, path)
		require.Error(t, err)
		return strings.ReplaceAll(strings.ReplaceAll(err.Error(), agent, "AGENT"), path, "PATH")
	}
	want := refusal("vault", "missing.md")
	for _, tc := range [][2]string{{"vault", ".git/config"}, {"vault", "../x"}, {"other", "notes/a.md"}, {"nobody", "notes/a.md"}} {
		assert.Equal(t, want, refusal(tc[0], tc[1]), "%v: one refusal for missing, forbidden, out of reach and absent", tc)
	}

	big := workdirWith(t, map[string]string{"big.bin": strings.Repeat("x", agentops.MaxFile+1)})
	profiles["vault"] = core.Profile{Name: "vault", Tags: []string{"home"}, Workdir: big}
	_, err = c.File(context.Background(), chatapi.By{Person: "alice", Operator: true}, "vault", "big.bin")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "larger than")
}

func TestAnAgentsLinksToItsOwnFilesBecomeButtons(t *testing.T) {
	wd := workdirWith(t, map[string]string{"notes/a.md": "a", "notes/b c.md": "b", ".git/config": "x"})
	p := core.Profile{Name: "vault", Workdir: wd}
	text := "See [a](notes/a.md), [b](notes/b%20c.md), [again](notes/a.md#x), [gone](notes/missing.md), " +
		"[git](.git/config), [up](../etc/passwd), [web](https://e.example/notes/a.md)."
	got := compiledBackends().fileActions(p, text)
	assert.Equal(t, []core.Action{
		{Label: "📎 a.md", Command: "/pao file vault notes/a.md"},
		{Label: "📎 b c.md", Command: "/pao file vault notes/b c.md"},
	}, got, "one button per file that may be sent, each once")

	var many strings.Builder
	for i := range 8 {
		name := filepath.Join("n", string(rune('a'+i))+".md")
		require.NoError(t, os.MkdirAll(filepath.Join(wd, "n"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(wd, name), []byte("x"), 0o644))
		many.WriteString("[x](" + name + ") ")
	}
	assert.Len(t, compiledBackends().fileActions(p, many.String()), maxFileButtons)

	m, ok := compiledBackends().entryMessage(p, core.Entry{Kind: core.KindMessage, Role: "assistant", Text: "[a](notes/a.md)"}, core.DefaultLevels(), 1)
	require.True(t, ok)
	assert.Len(t, m.Actions, 1, "the agent's own words carry the buttons")
	m, ok = compiledBackends().entryMessage(p, core.Entry{Kind: core.KindToolResult, Text: "[a](notes/a.md)"}, core.DefaultLevels(), 4)
	require.True(t, ok)
	assert.Empty(t, m.Actions, "pao's rendering of a tool result carries none")
}

func TestTheTerminalChannelSaysItCannotCarryFiles(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	require.NoError(t, os.WriteFile(filepath.Join(n.dir, "note.md"), []byte("x"), 0o644))
	got, err := n.client.Post(context.Background(), "human", "/pao file a note.md", "name", "a")
	require.NoError(t, err)
	assert.Equal(t, comm.ReplyNoFiles, got.Reply)
}

// A file is decided for one agent. If another agent takes its name, and its
// working directory at the same path, while the first is checked, neither the
// successor's file nor its size is handed over (#1142).
func TestAFileDecidedForOneAgentIsNotReadFromItsSuccessor(t *testing.T) {
	for _, tc := range []struct{ name, bobs string }{
		{"file", "bob's note"},
		{"size", strings.Repeat("x", agentops.MaxFile+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wd := workdirWith(t, map[string]string{"note.md": "alice's note"})
			reg := registry.New()
			require.NoError(t, reg.AddTemp(core.Profile{Name: "ant", User: "alice", Workdir: wd}, registry.TempInfo{}))
			var once sync.Once
			lookup := func(n string) (core.Profile, core.State, bool) {
				p, st, ok := reg.Lookup(n)
				once.Do(func() {
					// alice's ant is killed; bob's ant takes the name and the
					// same working directory.
					require.NoError(t, reg.Remove("ant"))
					require.NoError(t, os.WriteFile(filepath.Join(wd, "note.md"), []byte(tc.bobs), 0o644))
					require.NoError(t, reg.AddTemp(core.Profile{Name: "ant", User: "bob", Workdir: wd}, registry.TempInfo{}))
				})
				return p, st, ok
			}
			c := chatapi.Features{AgentFeature: agentops.Service{KeptDirs: compiledBackends().keptDirs,
				Reach: reach.Agents{Auth: allowEvery{}, Lookup: lookup, Instance: reg.Instance}}}

			_, err := c.File(context.Background(), alicePerson, "ant", "note.md")
			require.Error(t, err)
			assert.Contains(t, err.Error(), `no file "note.md" for agent "ant" that you may have`, "the one refusal, not bob's file or its size")

			if tc.name == "file" {
				f, err := c.File(context.Background(), chatapi.By{Person: "bob"}, "ant", "note.md")
				require.NoError(t, err)
				assert.Equal(t, "bob's note", string(f.Data), "bob still reads his own")
			}
		})
	}
}
