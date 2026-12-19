package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func prioritiesConfig(t *testing.T, body string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+body)
	write(t, filepath.Join(dir, "profiles", "a.yaml"), "name: a\nbackend: claude-code\n"+startup)
	return Load(filepath.Join(dir, "pao.yaml"))
}

// A node with no priorities set has high, exempt from the budget, normal and
// low, normal the default (ADR-0113 points 1, 2 and 5).
func TestANodesPrioritiesDefault(t *testing.T) {
	cfg, err := prioritiesConfig(t, "")
	require.NoError(t, err)
	p := cfg.Orchestrator.Priorities
	assert.Equal(t, []string{"high", "normal", "low"}, p.Order())
	assert.Equal(t, []string{"high"}, p.Exempt())
	assert.Equal(t, "normal", p.Default)
	assert.Empty(t, p.Notes())
}

// A node's own priorities are its labels, in its order, each gated or exempt,
// and a default exempt from the budget is noted, since every task made
// without a priority would take it.
func TestANodesOwnPrioritiesAreLoaded(t *testing.T) {
	cfg, err := prioritiesConfig(t, "priorities:\n  values:\n    - {name: p0, budget: exempt}\n    - {name: p1, budget: gated}\n    - {name: p2, budget: exempt}\n  default: p1\n")
	require.NoError(t, err)
	p := cfg.Orchestrator.Priorities
	assert.Equal(t, []string{"p0", "p1", "p2"}, p.Order())
	assert.Equal(t, []string{"p0", "p2"}, p.Exempt())
	assert.Empty(t, p.Notes())

	p.Default = "p2"
	require.Len(t, p.Notes(), 1)
	assert.Contains(t, p.Notes()[0], `the default priority "p2" is exempt from the budget`)
}

func TestANodesPrioritiesAreChecked(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"bad name":         {"priorities:\n  values:\n    - {name: P0, budget: gated}\n  default: P0\n", "must be lowercase"},
		"twice":            {"priorities:\n  values:\n    - {name: a, budget: gated}\n    - {name: a, budget: exempt}\n  default: a\n", `name "a" is listed twice`},
		"no budget":        {"priorities:\n  values:\n    - {name: a}\n  default: a\n", "budget must be gated or exempt"},
		"default not one":  {"priorities:\n  values:\n    - {name: a, budget: gated}\n  default: b\n", `priorities.default "b" is not one of the values`},
		"no default":       {"priorities:\n  values:\n    - {name: a, budget: gated}\n", `priorities.default "" is not one of the values`},
		"default, no list": {"priorities:\n  default: urgent\n", "is set with no values"},
	} {
		_, err := prioritiesConfig(t, c.body)
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), c.want, name)
		}
	}
	_, err := prioritiesConfig(t, "priorities:\n  default: normal\n")
	assert.NoError(t, err, "the default named alone is the default set's")
}
