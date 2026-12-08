package mcpsrv

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// fakeFiles owns every path under /own/ for boss, and records what it is
// asked to do.
type fakeFiles struct{ done []string }

func (f *fakeFiles) Owns(who access.Subject, path string) bool {
	return who == access.Agent("boss") && strings.HasPrefix(path, "/own/")
}

func (f *fakeFiles) Copy(_ context.Context, who access.Subject, from, to string) error {
	f.done = append(f.done, "copy "+who.Name+" "+from+" "+to)
	return nil
}

func (f *fakeFiles) Move(_ context.Context, who access.Subject, from, to string) error {
	f.done = append(f.done, "move "+who.Name+" "+from+" "+to)
	return nil
}

func (f *fakeFiles) Remove(_ context.Context, who access.Subject, path string) error {
	f.done = append(f.done, "remove "+who.Name+" "+path)
	return nil
}

func TestTheFileToolsActOnTheAgentsOwnFilesAfterTheGate(t *testing.T) {
	files := &fakeFiles{}
	var asked []gate.Request
	url := serve(t, sampleOps, Chain{NewOperatorResolver("op"), staticResolver{"agent-tok": access.Agent("boss")}},
		WithGate(recordingGate{allow: true, asked: &asked}), WithFiles(files))
	cs := connect(t, url, "agent-tok")
	for _, name := range FileTools {
		assert.Contains(t, listed(t, cs), name)
	}
	for _, name := range FileTools {
		assert.NotContains(t, listed(t, connect(t, url, "op")), name, "the operator has no files of its own here")
	}

	structured[fileOutput](t, cs, ToolCopyFile, map[string]any{"from": "/own/in/a.png", "to": "/own/src/a.png"})
	structured[fileOutput](t, cs, ToolMoveFile, map[string]any{"from": "/own/a", "to": "/own/b"})
	structured[fileOutput](t, cs, ToolRemoveFile, map[string]any{"path": "/own/b"})
	assert.Equal(t, []string{"copy boss /own/in/a.png /own/src/a.png", "move boss /own/a /own/b", "remove boss /own/b"}, files.done)
	require.Len(t, asked, 3)
	assert.Equal(t, "pao.copy_file", asked[0].Tool, "judged under pao's action name, which the gate's own-files check knows")
	assert.JSONEq(t, `{"from":"/own/in/a.png","to":"/own/src/a.png"}`, string(asked[0].Input))
	assert.Equal(t, "pao.move_file", asked[1].Tool)
	assert.Equal(t, "pao.remove_file", asked[2].Tool)
	assert.Equal(t, "boss", asked[0].Agent)
}

func TestAFileToolRefusesAPathNotItsOwnWithoutAskingAndADeniedOneDoesNothing(t *testing.T) {
	files := &fakeFiles{}
	var asked []gate.Request
	url := serve(t, sampleOps, staticResolver{"agent-tok": access.Agent("boss")}, WithGate(recordingGate{allow: false, asked: &asked}), WithFiles(files))
	cs := connect(t, url, "agent-tok")

	for _, args := range []map[string]any{
		{"from": "/elsewhere/a", "to": "/own/a"},
		{"from": "/own/a", "to": "/elsewhere/a"},
		{"from": "/own/a"},
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: ToolCopyFile, Arguments: args})
		require.NoError(t, err)
		assert.True(t, res.IsError, "%v", args)
	}
	assert.Empty(t, asked, "refused before the gate: no question for what the tool never does")

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: ToolRemoveFile, Arguments: map[string]any{"path": "/own/a"}})
	require.NoError(t, err)
	assert.True(t, res.IsError, "the gate refused it")
	assert.Len(t, asked, 1)
	assert.Empty(t, files.done, "nothing done that was refused")
}

func TestTheGateRulesLetTheFileToolsThroughTheHook(t *testing.T) {
	rules := GateRules(DefaultServerName)
	for _, name := range FileTools {
		assert.Contains(t, rules, gate.Rule{Tool: "mcp__pao__" + name, Effect: gate.EffectAllow}, name)
		for _, r := range rules {
			assert.NotEqual(t, ProxiedAction(name), r.Tool, "pao's own action has no rule: only an agent's own files let it through")
		}
	}
}
