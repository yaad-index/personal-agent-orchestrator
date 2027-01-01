package chanconf

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// memStore holds channels in memory and records what reaches it.
type memStore struct {
	channels []apitypes.ChannelConfigEntryJSON
	calls    []string
	claimed  []apitypes.ChannelConfigJSON
}

func (m *memStore) List(context.Context) (apitypes.ChannelConfigListJSON, error) {
	return apitypes.ChannelConfigListJSON{Owner: "alice", ManagedFile: "managed.yaml", Channels: m.channels,
		Providers: []apitypes.ProviderJSON{{Name: "tg", Kind: "bot", Credential: apitypes.CredentialStatusJSON{Resolves: true}, Channels: []string{"a", "b"}}}}, nil
}

// forSuffix names the person a change is made for, so a test sees that the
// store is told, to check the owner again as it writes.
func forSuffix(person string) string {
	if person == "" {
		return ""
	}
	return " for " + person
}

func (m *memStore) Put(_ context.Context, c apitypes.ChannelConfigJSON, forPerson string) error {
	m.calls = append(m.calls, "put "+c.Name+" "+c.Owner+forSuffix(forPerson))
	return nil
}

func (m *memStore) IssueClaim(_ context.Context, c apitypes.ChannelConfigJSON, forPerson string) (apitypes.ClaimTokenJSON, error) {
	m.calls = append(m.calls, "claim "+c.Name+" "+c.Owner+forSuffix(forPerson))
	m.claimed = append(m.claimed, c)
	return apitypes.ClaimTokenJSON{Token: "T"}, nil
}

func (m *memStore) Delete(_ context.Context, name, forPerson string) error {
	m.calls = append(m.calls, "delete "+name+forSuffix(forPerson))
	return nil
}

func newStore() *memStore {
	ch := func(name, owner string) apitypes.ChannelConfigEntryJSON {
		return apitypes.ChannelConfigEntryJSON{ChannelConfigJSON: apitypes.ChannelConfigJSON{Name: name, Owner: owner, AddedBy: owner, Provider: "tg", Target: "private"}}
	}
	given := ch("g", "bob")
	given.AddedBy = ""
	return &memStore{channels: []apitypes.ChannelConfigEntryJSON{ch("a", "alice"), ch("b", "bob"), given}}
}

func names(l apitypes.ChannelConfigListJSON) []string {
	var out []string
	for _, c := range l.Channels {
		out = append(out, c.Name)
	}
	return out
}

func TestTheAdminManagesEveryChannel(t *testing.T) {
	ctx := context.Background()
	st := newStore()
	s := Service{Store: st}
	l, err := s.List(ctx, reach.Admin)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "g"}, names(l))
	assert.True(t, l.Providers[0].Credential.Resolves, "the admin sees the provider's credential status")

	require.NoError(t, s.Put(ctx, reach.Admin, apitypes.ChannelConfigJSON{Name: "b", Owner: "carol"}))
	_, err = s.Claim(ctx, reach.Admin, apitypes.ChannelConfigJSON{Name: "c"})
	require.NoError(t, err)
	require.NoError(t, s.Delete(ctx, reach.Admin, "b"))
	assert.Equal(t, []string{"put b carol", "claim c ", "delete b"}, st.calls, "an open claim stays open for the admin")
}

func TestAPersonManagesOnlyTheirOwnChannels(t *testing.T) {
	ctx := context.Background()
	st := newStore()
	s := Service{Store: st}
	bob := reach.Person("bob")

	l, err := s.List(ctx, bob)
	require.NoError(t, err)
	assert.Equal(t, []string{"b"}, names(l))
	assert.Equal(t, []apitypes.ProviderJSON{{Name: "tg", Kind: "bot"}}, l.Providers, "a provider by name and kind only")
	assert.Empty(t, l.Owner)

	assert.ErrorIs(t, s.Delete(ctx, bob, "a"), apitypes.ErrNotFound)
	assert.ErrorIs(t, s.Delete(ctx, bob, "nope"), apitypes.ErrNotFound)
	// g is bob's by the admin's gift, not his claim: his to use, not to
	// change (ADR-0160)
	assert.ErrorIs(t, s.Delete(ctx, bob, "g"), apitypes.ErrNotFound)
	assert.ErrorIs(t, s.Put(ctx, bob, apitypes.ChannelConfigJSON{Name: "g", Owner: "bob"}), apitypes.ErrNotFound)
	_, err = s.Claim(ctx, bob, apitypes.ChannelConfigJSON{Name: "g", Target: "g1"})
	assert.ErrorIs(t, err, apitypes.ErrConflict, "a channel given to bob is not his to move")
	assert.ErrorIs(t, s.Put(ctx, bob, apitypes.ChannelConfigJSON{Name: "a", Owner: "bob"}), apitypes.ErrNotFound)
	assert.ErrorIs(t, s.Put(ctx, bob, apitypes.ChannelConfigJSON{Name: "b", Owner: "carol"}), apitypes.ErrForbidden, "bob keeps his channel his")
	_, err = s.Claim(ctx, bob, apitypes.ChannelConfigJSON{Name: "c", Owner: "carol"})
	assert.ErrorIs(t, err, apitypes.ErrForbidden)
	_, err = s.Claim(ctx, bob, apitypes.ChannelConfigJSON{Name: "a"})
	assert.ErrorIs(t, err, apitypes.ErrConflict, "alice's channel is not bob's to move")
	assert.Empty(t, st.calls, "nothing refused reaches the store")

	_, err = s.Claim(ctx, bob, apitypes.ChannelConfigJSON{Name: "c"})
	require.NoError(t, err)
	_, err = s.Claim(ctx, bob, apitypes.ChannelConfigJSON{Name: "b", Target: "g1"})
	require.NoError(t, err)
	require.NoError(t, s.Put(ctx, bob, apitypes.ChannelConfigJSON{Name: "b", Owner: "bob"}))
	require.NoError(t, s.Delete(ctx, bob, "b"))
	assert.Equal(t, []string{"claim c bob for bob", "claim b bob for bob", "put b bob for bob", "delete b for bob"}, st.calls,
		"bob's claim is always his, and the store is told each change is for him, to check the owner again as it writes")
}

func TestSomeoneUnknownManagesNoChannel(t *testing.T) {
	ctx := context.Background()
	s := Service{Store: newStore()}
	_, err := s.List(ctx, reach.Caller{})
	assert.ErrorIs(t, err, reach.ErrNoPerson)
	assert.ErrorIs(t, s.Delete(ctx, reach.Caller{}, "a"), reach.ErrNoPerson)
	_, err = s.Claim(ctx, reach.Caller{}, apitypes.ChannelConfigJSON{Name: "c"})
	assert.ErrorIs(t, err, reach.ErrNoPerson)

	_, err = Service{}.List(ctx, reach.Admin)
	assert.ErrorIs(t, err, apitypes.ErrConflict, "a node with no configuration file manages none")
}

// A group or topic target needs its group listed (config's checkTarget), and
// a chat claim gives only the target: the claim lists the group. A channel
// moving within its group keeps that group's settings and its target's topic.
func TestAClaimForAGroupOrTopicListsItsGroup(t *testing.T) {
	ctx := context.Background()
	st := newStore()
	st.channels = append(st.channels,
		apitypes.ChannelConfigEntryJSON{ChannelConfigJSON: apitypes.ChannelConfigJSON{Name: "fam", Owner: "bob", AddedBy: "bob", Provider: "tg", Target: "-100/7",
			Groups: []apitypes.GroupConfigJSON{{ID: "-100", Name: "family", Members: "operators", Topics: []apitypes.TopicConfigJSON{{ID: "7", Name: "chores"}}}}}},
		apitypes.ChannelConfigEntryJSON{ChannelConfigJSON: apitypes.ChannelConfigJSON{Name: "x", Owner: "alice", Provider: "tg", Target: "-300",
			Groups: []apitypes.GroupConfigJSON{{ID: "-300", Name: "work", Members: "operators"}}}})
	s := Service{Store: st}
	bob := reach.Caller{Person: "bob"}
	claim := func(c reach.Caller, def apitypes.ChannelConfigJSON) apitypes.ChannelConfigJSON {
		t.Helper()
		_, err := s.Claim(ctx, c, def)
		require.NoError(t, err)
		return st.claimed[len(st.claimed)-1]
	}

	got := claim(bob, apitypes.ChannelConfigJSON{Name: "work", Provider: "tg", Target: "-200"})
	assert.Equal(t, []apitypes.GroupConfigJSON{{ID: "-200", Name: "work-2", Members: "operators"}}, got.Groups,
		"a new group is named after the channel, with a suffix where a group has the name")
	got = claim(reach.Admin, apitypes.ChannelConfigJSON{Name: "open", Provider: "tg", Target: "-200/9"})
	assert.Equal(t, []apitypes.GroupConfigJSON{{ID: "-200", Name: "open", Members: "operators"}}, got.Groups, "an open topic claim lists its group")
	got = claim(bob, apitypes.ChannelConfigJSON{Name: "fam", Provider: "tg", Target: "-100/8"})
	assert.Equal(t, []apitypes.GroupConfigJSON{{ID: "-100", Name: "family", Members: "operators", Topics: []apitypes.TopicConfigJSON{}}}, got.Groups,
		"a move within the group keeps its name, and drops a topic that is no longer the target: its topics are given as none, not left out")
	got = claim(bob, apitypes.ChannelConfigJSON{Name: "fam", Provider: "tg", Target: "-100/7"})
	assert.Equal(t, []apitypes.TopicConfigJSON{{ID: "7", Name: "chores"}}, got.Groups[0].Topics, "the target's named topic is kept")
	got = claim(bob, apitypes.ChannelConfigJSON{Name: "fam", Provider: "tg", Target: "-400"})
	assert.Equal(t, []apitypes.GroupConfigJSON{{ID: "-400", Name: "fam", Members: "operators"}}, got.Groups,
		"a move to another group gets a new one; the old group's name goes with the channel it replaces")
	got = claim(bob, apitypes.ChannelConfigJSON{Name: "fam", Provider: "tg", Target: "private"})
	assert.Empty(t, got.Groups, "a private target lists no groups")
	given := []apitypes.GroupConfigJSON{{ID: "-500", Name: "mine", Members: "operators"}}
	got = claim(reach.Admin, apitypes.ChannelConfigJSON{Name: "y", Provider: "tg", Target: "-500", Groups: given})
	assert.Equal(t, given, got.Groups, "groups the claim gives are kept")
}

func TestAFreeNameStaysWithinThirtyTwo(t *testing.T) {
	long := "abcdefghijklmnopqrstuvwxyz012345"
	assert.Equal(t, "abcdefghijklmnopqrstuvwxyz0123-2", freeName(long, map[string]bool{long: true}))
	assert.Equal(t, "a-3", freeName("a", map[string]bool{"a": true, "a-2": true}))
}
