package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
)

func TestTheOperatorManagesSubjectsAndBindingsOverTheLocalChannel(t *testing.T) {
	n := startNodeWith(t, map[string]string{"bee": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.Providers = []config.Provider{{Name: "chat", Kind: "bot", CredentialEnv: "UNUSED"}}
	})
	ctx := context.Background()
	c := n.client

	assert.ErrorContains(t, c.AddSubject(ctx, "alice"), "409", "the node's owner is a person from its first start")
	assert.ErrorContains(t, c.AddSubject(ctx, "Not Valid"), "400")

	require.NoError(t, c.Bind(ctx, apitypes.BindingJSON{Channel: "chat", Sender: "1001", Subject: "alice"}))
	assert.ErrorContains(t, c.Bind(ctx, apitypes.BindingJSON{Channel: "chat", Sender: "1001", Subject: "alice"}), "409")
	assert.ErrorContains(t, c.Bind(ctx, apitypes.BindingJSON{Channel: "chat", Sender: "1", Subject: "ghost"}), "404")
	err := c.Bind(ctx, apitypes.BindingJSON{Channel: "other", Sender: "1002", Subject: "alice"})
	assert.ErrorContains(t, err, "400", "a binding under a name that is no provider would never be read")
	assert.ErrorContains(t, err, `no provider "other"`)

	bs, err := c.Bindings(ctx, "alice")
	require.NoError(t, err)
	assert.Equal(t, []apitypes.BindingJSON{{Channel: "chat", Sender: "1001", Subject: "alice"}}, bs)

	require.NoError(t, c.Revoke(ctx, "chat", "1001"))
	assert.ErrorContains(t, c.Revoke(ctx, "chat", "1001"), "404")

	require.NoError(t, c.Bind(ctx, apitypes.BindingJSON{Channel: "chat", Sender: "1001", Subject: "alice"}))
	require.NoError(t, c.RemoveSubject(ctx, "alice"))
	bs, err = c.Bindings(ctx, "")
	require.NoError(t, err)
	assert.Empty(t, bs, "removing a subject takes its bindings")
	assert.ErrorContains(t, c.RemoveSubject(ctx, "alice"), "404")

	require.NoError(t, c.AddSubject(ctx, "bob"))
	require.NoError(t, c.SetOperator(ctx, "bob", true))
	subs, err := c.Subjects(ctx)
	require.NoError(t, err)
	flags := map[string]bool{}
	for _, s := range subs {
		flags[s.Name] = s.Operator
	}
	assert.Equal(t, map[string]bool{"bob": true}, flags)
	assert.ErrorContains(t, c.SetOperator(ctx, "ghost", true), "404")
	require.NoError(t, c.SetOperator(ctx, "bob", false))

	inv, err := c.Invite(ctx, "bob", time.Hour)
	require.NoError(t, err)
	assert.NotEmpty(t, inv.Secret)
	invs, err := c.Invitations(ctx)
	require.NoError(t, err)
	require.Len(t, invs, 1)
	assert.Empty(t, invs[0].Secret, "the list never carries a secret")
	_, err = c.Invite(ctx, "ghost", 0)
	assert.ErrorContains(t, err, "404")
	require.NoError(t, c.RevokeInvitation(ctx, inv.ID))
	assert.ErrorContains(t, c.RevokeInvitation(ctx, inv.ID), "404")
}

func TestAPermissionChannelIsOneOfTheSubjectsOwnChannels(t *testing.T) {
	ids, err := identity.Open(filepath.Join(t.TempDir(), "identity.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ids.Close() })
	require.NoError(t, ids.AddSubject("alice"))
	a := identityAPI{s: ids, owners: channelOwners([]config.Channel{{Name: "dm", Owner: "alice"}, {Name: "team", Owner: "alice"}, {Name: "bobs", Owner: "bob"}})}
	ctx := context.Background()

	require.NoError(t, a.SetPermission(ctx, "alice", "team"))
	subs, err := a.Subjects(ctx)
	require.NoError(t, err)
	assert.Equal(t, "team", subs[0].Permission)
	require.NoError(t, a.SetChannel(ctx, "alice", "notification", "team"))
	require.NoError(t, a.SetChannel(ctx, "alice", "permission-ask", "dm"))
	for _, purpose := range []string{"notification", "permission-ask"} {
		assert.ErrorIs(t, a.SetChannel(ctx, "alice", purpose, "bobs"), apitypes.ErrBadRequest)
		assert.ErrorIs(t, a.SetChannel(ctx, "alice", purpose, "nope"), apitypes.ErrBadRequest)
	}
	subs, err = a.Subjects(ctx)
	require.NoError(t, err)
	assert.Equal(t, "team", subs[0].NotificationChannel)
	assert.Equal(t, "dm", subs[0].PermissionAskChannel)
	require.NoError(t, a.SetChannel(ctx, "alice", "notification", ""))
	base, notice, ask := ids.Channels("alice")
	assert.Equal(t, []string{"team", "", "dm"}, []string{base, notice, ask})

	err = a.SetPermission(ctx, "alice", "bobs")
	require.ErrorIs(t, err, apitypes.ErrBadRequest)
	assert.Contains(t, err.Error(), `channel "bobs" is bob's, not alice's`)
	assert.ErrorIs(t, a.SetPermission(ctx, "alice", "nope"), apitypes.ErrBadRequest)
	assert.ErrorIs(t, a.SetPermission(ctx, "ghost", ""), apitypes.ErrNotFound)
	assert.Equal(t, "team", ids.Permission("alice"), "nothing refused was kept")

	require.NoError(t, a.SetPermission(ctx, "alice", ""))
	assert.Empty(t, ids.Permission("alice"), "back to her private conversation")
	require.NoError(t, ids.SetOperator("alice", true))
	require.NoError(t, a.SetPermission(ctx, "alice", "dm"))
	require.NoError(t, ids.SetOperator("alice", false))
	assert.Equal(t, "dm", ids.Permission("alice"), "the operator flag and the permission channel are kept apart")
}

func TestAPersonIsNotAddedUnderANameSomethingAlreadyCarriesAsATag(t *testing.T) {
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(tempProfileYAML(script, "fake", "READY>", "claude-code")), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Profiles[0].Tags = []string{"team", "alice", "carol"}
		cfg.Profiles[0].User = "alice"
		cfg.Orchestrator.Owner = "olive"
	})
	ctx := context.Background()

	err := n.client.AddSubject(ctx, "team")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"team" is already a tag agent "bee" carries`)
	require.NoError(t, n.client.AddSubject(ctx, "temp"), "profiles carry no tags")
	assert.Error(t, n.client.AddSubject(ctx, "carol"), "carol's name on alice's agent would become a second owner tag")

	require.NoError(t, n.client.AddSubject(ctx, "alice"), "the agent's own user: her name there is her owner tag already")
	require.NoError(t, n.client.AddSubject(ctx, "dave"), "a name nothing carries")
	subs, err := n.client.Subjects(ctx)
	require.NoError(t, err)
	var names []string
	for _, s := range subs {
		names = append(names, s.Name)
	}
	assert.ElementsMatch(t, []string{"alice", "dave", "olive", "temp"}, names, "nothing refused was added; olive is the node's owner")
}

func TestProfileFilesCannotReserveAPersonTag(t *testing.T) {
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "broken.yaml"), []byte("name: broken\nprofile: {}\n"), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
	})
	err := n.client.AddSubject(context.Background(), "dave")
	require.NoError(t, err)
}

func TestASubjectsSkillsSourceIsSetOnlyOnceItReadsAsValid(t *testing.T) {
	ids, err := identity.Open(filepath.Join(t.TempDir(), "identity.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ids.Close() })
	require.NoError(t, ids.AddSubject("alice"))
	a := identityAPI{s: ids}
	ctx := context.Background()

	src := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(src, "a.md"), []byte("# a\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills:\n  - {name: a, file: a.md, description: about a}\n"), 0o600))
	require.NoError(t, a.SetSkills(ctx, "alice", src))
	subs, err := a.Subjects(ctx)
	require.NoError(t, err)
	assert.Equal(t, src, subs[0].Skills)

	broken := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(broken, "index.yaml"), []byte("skills:\n  - {name: a, file: gone.md, description: d}\n"), 0o600))
	for _, dir := range []string{broken, t.TempDir(), filepath.Join(src, "absent"), "relative"} {
		assert.ErrorIs(t, a.SetSkills(ctx, "alice", dir), apitypes.ErrBadRequest, dir)
	}
	assert.ErrorIs(t, a.SetSkills(ctx, "ghost", src), apitypes.ErrNotFound)
	subs, err = a.Subjects(ctx)
	require.NoError(t, err)
	assert.Equal(t, src, subs[0].Skills, "nothing refused was kept")

	require.NoError(t, a.SetSkills(ctx, "alice", ""), "removing needs no source")
	subs, err = a.Subjects(ctx)
	require.NoError(t, err)
	assert.Empty(t, subs[0].Skills)
}
