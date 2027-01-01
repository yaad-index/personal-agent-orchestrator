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
	return apitypes.ClaimTokenJSON{Token: "T"}, nil
}

func (m *memStore) Delete(_ context.Context, name, forPerson string) error {
	m.calls = append(m.calls, "delete "+name+forSuffix(forPerson))
	return nil
}

func newStore() *memStore {
	ch := func(name, owner string) apitypes.ChannelConfigEntryJSON {
		return apitypes.ChannelConfigEntryJSON{ChannelConfigJSON: apitypes.ChannelConfigJSON{Name: name, Owner: owner, Provider: "tg", Target: "private"}}
	}
	return &memStore{channels: []apitypes.ChannelConfigEntryJSON{ch("a", "alice"), ch("b", "bob")}}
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
	assert.Equal(t, []string{"a", "b"}, names(l))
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
