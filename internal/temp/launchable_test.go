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
	// needs it held. crew and loose are registered too; loose gives auto mode.
	e.m.Undefined = func(tags []string) (string, bool) {
		for _, t := range tags {
			if t != "opsbot" && t != "crew" && t != "loose" {
				return t, true
			}
		}
		return "", false
	}
	e.m.Loosens = func(tags []string) (string, bool) {
		if slices.Contains(tags, "loose") {
			return "loose", true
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

	// the tag that makes researcher launchable is one Spawn takes from her
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Tags: []string{"crew"}, Requester: carol})
	require.NoError(t, err, "Spawn takes the tag Launchable offered researcher on")
	assert.True(t, slices.ContainsFunc(e.spawned(), func(v registry.TempView) bool { return v.Info.Profile == "researcher" }))

	// a tag her record still lists but Spawn would refuse offers nothing
	for _, tc := range []struct{ tag, why string }{
		{"stale", "a tag the node configuration no longer defines"},
		{"loose", "a tag that gives auto mode"},
	} {
		held = []string{tc.tag}
		assert.False(t, launchable(t, e.m, carol, "researcher"), tc.why)
		_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Tags: []string{tc.tag}, Requester: carol})
		require.ErrorIs(t, err, ErrBadRequest, "Spawn refuses %s too", tc.why)
	}
}

// An admin person, such as the node's owner without the operator's flag,
// holds every tag, but a profile with no tag of its own is still launched with
// a tag Spawn takes: one the node defines, that gives no auto or skip mode.
// With none such, they are offered no such profile, as Spawn refuses it.
func TestAnAdminPersonIsOfferedAnUntaggedProfileOnlyWithATagSpawnTakes(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	var defined []string
	e.m.Undefined = func(tags []string) (string, bool) {
		for _, t := range tags {
			if !slices.Contains(defined, t) {
				return t, true
			}
		}
		return "", false
	}
	e.m.Defined = func() []string { return defined }
	e.m.Loosens = func(tags []string) (string, bool) {
		if slices.Contains(tags, "loose") {
			return "loose", true
		}
		return "", false
	}
	e.m.TagPolicy = access.TagPolicy{Person: func(name string) (bool, []string) { return name == "alice", []string{"stale"} }}
	alice := access.Person("alice")

	for _, tc := range []struct {
		defined []string
		why     string
	}{
		{nil, "no tag is defined"},
		{[]string{"loose"}, "the one tag defined gives auto mode"},
	} {
		defined = tc.defined
		assert.False(t, launchable(t, e.m, alice, "researcher"), tc.why)
		_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Requester: alice})
		require.ErrorIs(t, err, ErrNotFound, "Spawn refuses a launch with no tag when %s", tc.why)
		for _, tag := range append([]string{"stale"}, tc.defined...) {
			_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Tags: []string{tag}, Requester: alice})
			require.ErrorIs(t, err, ErrBadRequest, "Spawn refuses %s when %s", tag, tc.why)
		}
	}

	defined = []string{"loose", "crew"}
	assert.True(t, launchable(t, e.m, alice, "researcher"), "crew is defined and gives no auto mode")
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Tags: []string{"crew"}, Requester: alice})
	require.NoError(t, err, "Spawn takes the tag Launchable offered researcher on")

	// where every tag is defined, an admin can always name one
	e.m.Undefined, e.m.Defined = nil, nil
	assert.True(t, launchable(t, e.m, alice, "researcher"))
}

// A person's launch is decided on the tags they hold (ADR-0160): a grant
// naming an agent gives them nothing, so a person holding no tag is offered
// no profile, and Spawn refuses them even the agent the grant names.
func TestANameGrantOffersAPersonNoProfile(t *testing.T) {
	e := newEnv(t, map[string]string{"wasp": launchYAML, "researcher": launchYAML})
	carol := access.Person("carol")
	e.m.Auth = access.Matrix{Grants: grantsOf{{Subject: carol, Kind: access.ResourceAgent, Name: "wasp"}}}
	e.m.TagPolicy = access.TagPolicy{Person: func(string) (bool, []string) { return false, nil }}

	assert.False(t, launchable(t, e.m, carol, "wasp"), "the grant naming wasp gives carol no launch")
	assert.False(t, launchable(t, e.m, carol, "researcher"))
	for _, req := range []SpawnRequest{
		{Profile: "wasp", Requester: carol},
		{Profile: "wasp", Name: "wasp", Requester: carol},
	} {
		_, err := e.m.Spawn(context.Background(), req)
		require.ErrorIs(t, err, ErrNotFound, "Spawn refuses what Launchable does, named %q", req.Name)
	}
}

// A profile set that does not load is an error, not a list with nothing in it.
func TestLaunchableSaysWhenTheProfilesDoNotLoad(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.LaunchProfiles = func() (*launch.Set, error) { return nil, errors.New("broken") }
	_, err := e.m.Launchable(access.Person("carol"))
	require.Error(t, err)
}
