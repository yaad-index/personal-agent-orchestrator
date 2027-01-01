package catalog

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

func service() Service {
	return Service{
		Tags: func() ([]apitypes.TagJSON, error) {
			return []apitypes.TagJSON{{Name: "ops", Registered: true, Held: true, Carried: true}, {Name: "secret", Registered: true, Held: true}}, nil
		},
		Profiles: func(who access.Subject) ([]apitypes.LaunchProfileJSON, func(string) bool, error) {
			may := func(profile string) bool { return who == access.Person("bob") && profile == "coder" }
			return []apitypes.LaunchProfileJSON{{Name: "coder", Account: "work"}, {Name: "opsbot", Account: "ops"}}, may, nil
		},
		Policy: access.TagPolicy{Person: func(name string) (bool, []string) {
			switch name {
			case "alice":
				return true, nil
			case "bob":
				return false, []string{"ops", "bobs"}
			}
			return false, nil
		}},
	}
}

func tagNames(ts []apitypes.TagJSON) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.Name)
	}
	return out
}

func TestTheAdminIsOfferedEveryTagAndProfile(t *testing.T) {
	ctx := context.Background()
	for _, c := range []reach.Caller{reach.Admin, {Person: "alice"}} {
		tags, err := service().HeldTags(ctx, c)
		require.NoError(t, err)
		assert.Equal(t, []string{"ops", "secret"}, tagNames(tags), "%+v", c)
	}
	ps, err := service().LaunchProfiles(ctx, reach.Admin)
	require.NoError(t, err)
	assert.Equal(t, []apitypes.LaunchProfileJSON{{Name: "coder", Account: "work"}, {Name: "opsbot", Account: "ops"}}, ps)
}

func TestAPersonIsOfferedTheirOwnTagsAndTheProfilesTheyMayLaunch(t *testing.T) {
	ctx := context.Background()
	tags, err := service().HeldTags(ctx, reach.Person("bob"))
	require.NoError(t, err)
	assert.Equal(t, []apitypes.TagJSON{{Name: "bobs", Held: true}, {Name: "ops", Registered: true, Held: true, Carried: true}}, tags,
		"bob's record tags, one the node does not know included; never secret")

	ps, err := service().LaunchProfiles(ctx, reach.Person("bob"))
	require.NoError(t, err)
	assert.Equal(t, []apitypes.LaunchProfileJSON{{Name: "coder"}}, ps, "only what his launch would be allowed, without its account")

	tags, err = service().HeldTags(ctx, reach.Person("carol"))
	require.NoError(t, err)
	assert.Empty(t, tags)
	_, err = service().HeldTags(ctx, reach.Caller{})
	assert.ErrorIs(t, err, reach.ErrNoPerson)
	_, err = service().LaunchProfiles(ctx, reach.Caller{})
	assert.ErrorIs(t, err, reach.ErrNoPerson)
}

// A tag made admin-only while it stays on a person's record is no longer
// theirs to give, so it is not offered; a tag the node does not know stays.
func TestATagMadeAdminOnlyIsNotOfferedToAPerson(t *testing.T) {
	s := service()
	s.Policy.AdminOnly = func(tag string) bool { return tag == "ops" }
	tags, err := s.HeldTags(context.Background(), reach.Person("bob"))
	require.NoError(t, err)
	assert.Equal(t, []apitypes.TagJSON{{Name: "bobs", Held: true}}, tags)
	holder := access.Holder{Policy: s.Policy}
	for _, tag := range tags {
		assert.True(t, holder.Holds(access.Person("bob"), access.Spawn, tag.Name), "every tag offered is one a launch accepts: %s", tag.Name)
	}
	assert.False(t, holder.Holds(access.Person("bob"), access.Spawn, "ops"))

	tags, err = s.HeldTags(context.Background(), reach.Person("alice"))
	require.NoError(t, err)
	assert.Equal(t, []string{"ops", "secret"}, tagNames(tags), "an admin still holds an admin-only tag")
}

func TestAProfileLoadErrorIsNotAnEmptyList(t *testing.T) {
	s := service()
	s.Profiles = func(access.Subject) ([]apitypes.LaunchProfileJSON, func(string) bool, error) {
		return nil, nil, errors.New("broken")
	}
	_, err := s.LaunchProfiles(context.Background(), reach.Person("bob"))
	require.Error(t, err)
}
