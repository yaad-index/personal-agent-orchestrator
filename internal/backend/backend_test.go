package backend

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// partial is an adapter that can shut out only some categories and owns one
// option.
type partial struct{ can []Category }

func (p partial) Isolates() []Category { return p.can }
func (partial) Owned(command string) []string {
	if strings.Contains(command, "--owned") {
		return []string{"--owned"}
	}
	return nil
}
func (partial) Command(p core.Profile, _ Launch) (Start, error) {
	return Start{Command: p.Startup.Command + " --isolated", Env: []string{"ISOLATED=1"}}, nil
}

func profile(backend string, inherit ...string) core.Profile {
	return core.Profile{Name: "a", Backend: backend, Startup: core.Startup{Command: "run"}, Inherit: inherit}
}

var all = []string{"instructions", "mcp", "skills", "settings", "memory"}

func TestInheritNamesOnlyCategoriesEachOnce(t *testing.T) {
	got, err := Inherits(profile("x", "mcp", "memory"))
	require.NoError(t, err)
	assert.Equal(t, map[Category]bool{MCP: true, Memory: true}, got)

	got, err = Inherits(profile("x"))
	require.NoError(t, err)
	assert.Empty(t, got, "no list inherits nothing")

	_, err = Inherits(profile("x", "plugins"))
	assert.ErrorContains(t, err, `"plugins" is not a category`)
	_, err = Inherits(profile("x", "mcp", "mcp"))
	assert.ErrorContains(t, err, "named twice")
}

func TestABackendWithNoAdapterRunsOnlyAProfileThatInheritsEverything(t *testing.T) {
	tb := Table{}
	err := tb.Check(profile("other", "mcp"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `backend "other" has no adapter`)
	assert.Contains(t, err.Error(), "instructions, skills, settings, memory", "every category it cannot shut out is named")
	assert.NotContains(t, err.Error(), "mcp,", "an inherited category is not named")
	_, err = tb.Command(profile("other", "mcp"), Launch{})
	assert.Error(t, err, "it is not started either")

	require.NoError(t, tb.Check(profile("other", all...)))
	s, err := tb.Command(profile("other", all...), Launch{})
	require.NoError(t, err)
	assert.Equal(t, Start{Command: "run"}, s, "its own command, unchanged, and nothing added to its environment")
}

func TestAnAdapterThatCannotShutOutACategoryRefusesAProfileThatDoesNotInheritIt(t *testing.T) {
	tb := Table{"p": partial{can: []Category{Instructions, MCP, Skills, Settings}}}
	err := tb.Check(profile("p"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `the "p" backend adapter cannot shut out memory`)
	_, err = tb.Command(profile("p"), Launch{})
	assert.Error(t, err)

	require.NoError(t, tb.Check(profile("p", "memory")))
	s, err := tb.Command(profile("p", "memory"), Launch{})
	require.NoError(t, err)
	assert.Equal(t, Start{Command: "run --isolated", Env: []string{"ISOLATED=1"}}, s, "the adapter's command and environment")
}

func TestAProfileThatSetsAnOptionItsAdapterOwnsIsRefused(t *testing.T) {
	tb := Table{"p": partial{can: Categories}}
	p := profile("p", all...)
	p.Startup.Command = "run --owned x"
	err := tb.Check(p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `sets --owned, which the "p" backend adapter sets itself`)
	assert.Error(t, tb.Check(p), "inheriting everything does not make it the profile's")
	_, err = tb.Command(p, Launch{})
	assert.Error(t, err)
}

type egresser struct {
	partial
	hosts []string
}

func (e egresser) PassHosts(core.Profile) []string { return e.hosts }

func TestABackendsOwnHostsArePassedBeforeAProfilesEachOnce(t *testing.T) {
	tbl := Table{"own": egresser{hosts: []string{"api.model.example"}}, "plain": partial{}}
	p := profile("own")
	p.Egress.Pass = []string{"registry.acme.example", "api.model.example"}
	assert.Equal(t, []string{"api.model.example", "registry.acme.example"}, tbl.Pass(p))
	p.Backend = "plain"
	assert.Equal(t, []string{"registry.acme.example", "api.model.example"}, tbl.Pass(p), "a backend with no hosts of its own adds none")
	p.Egress.Pass = nil
	assert.Empty(t, tbl.Pass(p))
}

// disabler is a partial adapter that can also turn its backend's tools off.
type disabler struct{ partial }

func (disabler) BuiltinTools() []string { return []string{"Bash", "Find", "Read", "Search"} }
func (disabler) ToolsVersion() string   { return "Fake 1.2" }
func (disabler) PaoNeeds() []string     { return []string{"Search"} }

func TestATurnedOffToolIsRefusedOnABackendThatCannotTurnItOff(t *testing.T) {
	off, none := []string{"Bash"}, []string{}
	with := func(backend string, list *[]string) core.Profile {
		p := profile(backend, all...)
		p.Tools = core.Tools{Disable: list}
		return p
	}
	tb := Table{"p": partial{can: Categories}, "d": disabler{partial{can: Categories}}}

	err := tb.Check(with("p", &off))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `tools.disable names Bash, but the "p" backend cannot turn its tools off`)
	_, err = tb.Command(with("p", &off), Launch{})
	assert.Error(t, err, "and it is not started")
	assert.Error(t, tb.Check(with("other", &off)), "nor on a backend with no adapter")

	require.NoError(t, tb.Check(with("d", &off)), "an adapter that can turn tools off takes it")
	require.NoError(t, tb.Check(with("p", &none)), "an empty list asks nothing of the backend")
	require.NoError(t, tb.Check(with("p", nil)))

	for name, tools := range map[string]core.Tools{
		"all":  {All: true},
		"keep": {Keep: &off},
	} {
		p := profile("p", all...)
		p.Tools = tools
		err := tb.Check(p)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), `but the "p" backend cannot turn its tools off`, name)
		assert.Contains(t, err.Error(), map[string]string{"all": "tools.disable is all", "keep": "tools.keep is set"}[name])
		p.Backend = "d"
		require.NoError(t, tb.Check(p), name)
	}
	empty := core.Tools{Keep: &none}
	p := profile("p", all...)
	p.Tools = empty
	require.Error(t, tb.Check(p), "keep: [] turns every tool off, so it too asks the backend")
}

func TestANameTheBackendDoesNotListIsRefusedAndSaysWhy(t *testing.T) {
	tb := Table{"d": disabler{partial{can: Categories}}}
	for name, tools := range map[string]core.Tools{
		"disable": {Disable: &[]string{"Read", "Grep"}},
		"keep":    {Keep: &[]string{"Read", "Grep"}},
	} {
		p := profile("d", all...)
		p.Tools = tools
		assert.EqualError(t, tb.Check(p), `tools.`+name+` names "Grep", which is not a built-in tool of the "d" backend as pao lists them for Fake 1.2: a tool newer than that needs pao to list it`)
	}
	p := profile("d", all...)
	p.Tools = core.Tools{Disable: &[]string{"Bash(git push *)", "Read"}}
	require.NoError(t, tb.Check(p), "a rule names the tool it is a rule for")
	p.Tools = core.Tools{Disable: &[]string{"Grep(x)"}}
	assert.ErrorContains(t, tb.Check(p), `names "Grep(x)"`, "and that tool must be listed")
}

func TestToolsPaoNeedsStayOnWhateverTheForm(t *testing.T) {
	d := disabler{}
	p := profile("d")
	for name, c := range map[string]struct {
		tools         core.Tools
		off, kept, on []string
		keeps         bool
	}{
		"none":         {core.Tools{}, nil, nil, nil, false},
		"disable":      {core.Tools{Disable: &[]string{"Bash", "Search", "Search(x)"}}, []string{"Bash"}, []string{"Search"}, nil, false},
		"disable rule": {core.Tools{Disable: &[]string{"Bash(git *)"}}, []string{"Bash(git *)"}, nil, nil, false},
		"all":          {core.Tools{All: true}, []string{"Bash", "Find", "Read"}, []string{"Search"}, []string{"Search"}, true},
		"keep":         {core.Tools{Keep: &[]string{"Read"}}, []string{"Bash", "Find"}, []string{"Search"}, []string{"Read", "Search"}, true},
		"keep needed":  {core.Tools{Keep: &[]string{"Search", "Read"}}, []string{"Bash", "Find"}, nil, []string{"Read", "Search"}, true},
	} {
		p.Tools = c.tools
		off, kept := ToolsOff(p, d)
		assert.Equal(t, c.off, off, name)
		assert.Equal(t, c.kept, kept, name)
		on, keeps := ToolsOn(p, d)
		assert.Equal(t, c.keeps, keeps, name)
		if c.keeps {
			assert.Equal(t, c.on, on, name)
		} else {
			assert.Nil(t, on, name)
		}
	}
}

type withProject struct{ partial }

func (withProject) KeptDirs() []string { return []string{".own"} }
func (withProject) Command(_ core.Profile, l Launch) (Start, error) {
	return Start{Command: "normal", Project: &ProjectSettings{Dir: l.MCPServer, Command: "mounted"}}, nil
}

func TestProjectUsesOnlyItsAdaptersDirectory(t *testing.T) {
	table := Table{"first": withProject{}}
	p := profile("first", all...)
	_, err := table.Command(p, Launch{MCPServer: ".other"})
	require.ErrorContains(t, err, "selected adapter")
	_, err = table.Command(p, Launch{MCPServer: ".own"})
	require.NoError(t, err)
}

func TestBuiltinsSaysWhatIsOnWhatIsOffAndWhoseSettingItIs(t *testing.T) {
	tb := Table{"d": disabler{}, "p": partial{}}
	def := core.Tools{Disable: &[]string{"Find"}}
	p := profile("d")

	b, ok := tb.Builtins(p, core.Tools{})
	require.True(t, ok)
	assert.Equal(t, Builtins{On: []string{"Bash", "Find", "Read", "Search"}, Off: []string{}, Limited: []string{}, Version: "Fake 1.2"}, b, "nothing set: every tool on")

	b, _ = tb.Builtins(p, def)
	assert.Equal(t, "disable", b.Form)
	assert.True(t, b.FromDefault)
	assert.Equal(t, []string{"Find"}, b.Off)
	assert.Equal(t, []string{"Bash", "Read", "Search"}, b.On)

	p.Tools = core.Tools{Disable: &[]string{"Bash(rm *)", "Search"}}
	b, _ = tb.Builtins(p, def)
	assert.False(t, b.FromDefault, "its own form replaces the default")
	assert.Equal(t, []string{"Bash(rm *)"}, b.Limited)
	assert.Empty(t, b.Off)
	assert.Equal(t, []string{"Search"}, b.Kept)
	assert.Equal(t, []string{"Bash", "Find", "Read", "Search"}, b.On, "a limited tool is on, and so is one pao needs")

	p.Tools = core.Tools{All: true}
	b, _ = tb.Builtins(p, def)
	assert.Equal(t, "all", b.Form)
	assert.Equal(t, []string{"Search"}, b.On)
	assert.Equal(t, []string{"Bash", "Find", "Read"}, b.Off)

	p.Tools = core.Tools{Keep: &[]string{"Read"}}
	b, _ = tb.Builtins(p, def)
	assert.Equal(t, "keep", b.Form)
	assert.Equal(t, []string{"Read", "Search"}, b.On)
	assert.Equal(t, []string{"Bash", "Find"}, b.Off)

	p.Tools = core.Tools{Disable: &[]string{}}
	b, _ = tb.Builtins(p, def)
	assert.Empty(t, b.Form, "an empty list turns nothing off")
	assert.False(t, b.FromDefault)

	_, ok = tb.Builtins(profile("p"), def)
	assert.False(t, ok, "a backend that cannot turn its tools off has no list to show")
}
