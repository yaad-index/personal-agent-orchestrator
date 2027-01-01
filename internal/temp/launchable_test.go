package temp

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

type allowAll struct{}

func (allowAll) Allow(access.Subject, access.Action, access.Resource) bool { return true }

// Launchable is the decision Spawn makes, so a list of the profiles a person
// may launch offers none their launch would be refused (#1143).
func TestLaunchableIsTheDecisionSpawnMakes(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML, "opsbot": launchYAML})
	e.m.Auth = allowAll{}
	// opsbot is a registered tag: an agent from it carries it, so launching one
	// needs it held
	e.m.Undefined = func(tags []string) (string, bool) {
		for _, t := range tags {
			if t != "opsbot" {
				return t, true
			}
		}
		return "", false
	}
	e.m.TagPolicy = access.TagPolicy{Person: func(name string) (bool, []string) { return name == "alice", nil }}

	carol := access.Person("carol")
	assert.True(t, e.m.Launchable(carol, "researcher"))
	assert.False(t, e.m.Launchable(carol, "opsbot"), "carol does not hold opsbot")
	assert.False(t, e.m.Launchable(carol, "nosuch"))
	assert.False(t, e.m.Launchable(access.Person("dave"), "researcher"), "dave is not a registered person")
	assert.True(t, e.m.Launchable(access.Person("alice"), "opsbot"), "an admin holds every tag")
	assert.True(t, e.m.Launchable(access.Operator, "opsbot"))

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "opsbot", Requester: carol})
	require.ErrorIs(t, err, ErrNotFound, "Spawn refuses what Launchable does")
	assert.False(t, slices.ContainsFunc(e.spawned(), func(v registry.TempView) bool { return v.Info.Profile == "opsbot" }))
}
