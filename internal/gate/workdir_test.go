package gate

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ownedUnder is an Owned whose agents own every path under their own prefix.
type ownedUnder struct {
	dirs  map[string]string
	calls []string
}

func (o *ownedUnder) Owns(agent, path string) bool {
	o.calls = append(o.calls, agent+" "+path)
	d, ok := o.dirs[agent]
	return ok && strings.HasPrefix(path, d+"/")
}

func TestAnAgentReadsAndWritesItsOwnFilesUnasked(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, "", &fakeJudge{v: VerdictDeny}, asker)
	g.AutoAllow = map[Risk]bool{}
	o := &ownedUnder{dirs: map[string]string{"a": "/wd/a"}}
	g.Owned = o

	for _, c := range []struct{ tool, input string }{
		{"Read", `{"file_path":"/wd/a/x.go"}`},
		{"Write", `{"file_path":"/wd/a/new.txt","content":"hi"}`},
		{"Edit", `{"file_path":"/wd/a/x.go","old_string":"a","new_string":"b"}`},
		{"MultiEdit", `{"file_path":"/wd/a/x.go","edits":[]}`},
		{"NotebookEdit", `{"notebook_path":"/wd/a/n.ipynb","new_source":"x"}`},
	} {
		d := g.Decide(context.Background(), req(c.tool, c.input))
		assert.True(t, d.Allow, c.tool)
		assert.Equal(t, "workdir", d.Via, c.tool)
	}
	assert.Empty(t, asker.asked(), "with no risk level allowed, and a judge that denies")
}

func TestAFileOutsideItsWorkdirOrAnotherToolIsDecidedAsBefore(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, "", nil, asker)
	o := &ownedUnder{dirs: map[string]string{"a": "/wd/a", "b": "/wd/b"}}
	g.Owned = o

	for _, c := range []struct{ tool, input, why string }{
		{"Write", `{"file_path":"/wd/b/x.txt","content":"hi"}`, "another agent's workdir"},
		{"Write", `{"file_path":"/etc/passwd","content":"hi"}`, "outside"},
		{"Write", `{"content":"hi"}`, "no path"},
		{"Write", `{"file_path":7}`, "a path that is not a string"},
		{"Bash", `{"command":"echo hi > /wd/a/x.txt"}`, "a shell, even into the workdir"},
		{"Write", `{"notebook_path":"/wd/a/x"}`, "the field of another tool"},
	} {
		d := g.Decide(context.Background(), req(c.tool, c.input))
		assert.NotEqual(t, "workdir", d.Via, c.why)
		assert.False(t, d.Allow, c.why)
	}
	assert.Len(t, asker.asked(), 6, "each went to the operator, who said no")

	g.Owned = nil
	d := g.Decide(context.Background(), req("Write", `{"file_path":"/wd/a/x.txt","content":"hi"}`))
	assert.Equal(t, "operator", d.Via, "a gate that knows no workdirs allows nothing by them")
}

func TestARuleAndARefusedStandingComeBeforeTheWorkdir(t *testing.T) {
	stored := `[{"tool":"Write","match":"secrets","effect":"deny","source":"config"},{"tool":"Edit","match":"prod","effect":"ask","source":"config"}]`
	asker := &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, stored, nil, asker)
	g.Owned = &ownedUnder{dirs: map[string]string{"a": "/wd/a"}}

	d := g.Decide(context.Background(), req("Write", `{"file_path":"/wd/a/secrets.env","content":"x"}`))
	assert.False(t, d.Allow)
	assert.Equal(t, "rule", d.Via, "a deny rule")

	d = g.Decide(context.Background(), req("Edit", `{"file_path":"/wd/a/prod.yaml","old_string":"a","new_string":"b"}`))
	assert.False(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "an ask rule")
	require.Len(t, asker.asked(), 1)

	g.Standing = &fakeStanding{c: Refused, why: "its task's tag is gone"}
	d = g.Decide(context.Background(), req("Write", `{"file_path":"/wd/a/x.txt","content":"x"}`))
	assert.False(t, d.Allow)
	assert.Equal(t, "standing", d.Via, "a task's refused standing")
}

func TestPaosFileToolsOnFilesItOwnsAreAllowedOnlyWhenItOwnsEveryOne(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, "", &fakeJudge{v: VerdictDeny}, asker)
	g.AutoAllow = map[Risk]bool{}
	g.Owned = &ownedUnder{dirs: map[string]string{"a": "/wd/a", "b": "/wd/b"}}

	for _, c := range []struct{ tool, input string }{
		{"pao.copy_file", `{"from":"/wd/a/in/photo.png","to":"/wd/a/src/photo.png"}`},
		{"pao.move_file", `{"from":"/wd/a/x","to":"/wd/a/y"}`},
		{"pao.remove_file", `{"path":"/wd/a/x"}`},
	} {
		d := g.Decide(context.Background(), req(c.tool, c.input))
		assert.True(t, d.Allow, c.tool)
		assert.Equal(t, "workdir", d.Via, c.tool)
	}
	assert.Empty(t, asker.asked())

	for _, c := range []struct{ tool, input, why string }{
		{"pao.copy_file", `{"from":"/wd/b/photo.png","to":"/wd/a/photo.png"}`, "from another agent's"},
		{"pao.copy_file", `{"from":"/wd/a/photo.png","to":"/tmp/photo.png"}`, "out of its own"},
		{"pao.move_file", `{"from":"/wd/a/x"}`, "no destination"},
		{"pao.remove_file", `{"file_path":"/wd/a/x"}`, "the field of another tool"},
		{"copy_file", `{"from":"/wd/a/x","to":"/wd/a/y"}`, "not pao's action name"},
	} {
		d := g.Decide(context.Background(), req(c.tool, c.input))
		assert.NotEqual(t, "workdir", d.Via, c.why)
		assert.False(t, d.Allow, c.why)
	}
}
