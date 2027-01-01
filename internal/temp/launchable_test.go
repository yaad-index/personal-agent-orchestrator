package temp

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

type allowAll struct{}

func launchable(t *testing.T, m *Manager, who access.Subject, profile string) bool {
	t.Helper()
	may, err := m.Launchable(who)
	require.NoError(t, err)
	return may(profile)
}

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
	held := []string{"crew"}
	e.m.TagPolicy = access.TagPolicy{Person: func(name string) (bool, []string) {
		if name == "carol" {
			return false, held
		}
		return name == "alice", nil
	}}

	carol := access.Person("carol")
	assert.True(t, launchable(t, e.m, carol, "researcher"), "researcher has no tag of its own: carol launches it with one she holds")
	held = nil
	assert.False(t, launchable(t, e.m, carol, "researcher"), "holding no tag, carol has none to launch it with (ADR-0160)")
	held = []string{"crew"}
	assert.False(t, launchable(t, e.m, carol, "opsbot"), "carol does not hold opsbot")
	assert.False(t, launchable(t, e.m, carol, "nosuch"))
	assert.False(t, launchable(t, e.m, access.Person("dave"), "researcher"), "dave is not a registered person")
	assert.True(t, launchable(t, e.m, access.Person("alice"), "opsbot"), "an admin holds every tag")
	assert.True(t, launchable(t, e.m, access.Operator, "opsbot"))

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "opsbot", Requester: carol})
	require.ErrorIs(t, err, ErrNotFound, "Spawn refuses what Launchable does")
	assert.False(t, slices.ContainsFunc(e.spawned(), func(v registry.TempView) bool { return v.Info.Profile == "opsbot" }))
}

// A grant naming one agent does not cover the agent a launch with no name
// gives, <profile>-<hex>, so such a grant offers no profile: Spawn would
// refuse it (#1143).
func TestAGrantNamingOneAgentOffersNoProfile(t *testing.T) {
	e := newEnv(t, map[string]string{"wasp": launchYAML, "researcher": launchYAML})
	carol := access.Person("carol")
	e.m.Auth = access.Matrix{Grants: grantsOf{{Subject: carol, Kind: access.ResourceAgent, Name: "wasp"}}}
	e.m.TagPolicy = access.TagPolicy{Person: func(string) (bool, []string) { return false, nil }}

	assert.False(t, launchable(t, e.m, carol, "wasp"), "the agent would be wasp-<hex>, which the grant does not name")
	assert.False(t, launchable(t, e.m, carol, "researcher"))
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "wasp", Requester: carol})
	require.ErrorIs(t, err, ErrNotFound, "Spawn refuses what Launchable does")
}

// A profile set that does not load is an error, not a list with nothing in it.
func TestLaunchableSaysWhenTheProfilesDoNotLoad(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.LaunchProfiles = func() (*launch.Set, error) { return nil, errors.New("broken") }
	_, err := e.m.Launchable(access.Person("carol"))
	require.Error(t, err)
}
