package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/catalog"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chanconf"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
)

const chatProfileYAML = `description: reads and reports
backend: claude-code
startup:
  command: "run-agent --name {name}"
  ready_pattern: "READY>"
  ready_timeout: 30s
transcript:
  format: harness-jsonl
workdir:
  files:
    README.md: hello
tools: [Read]
`

// peopleInChat is twoPeople with the rest of the chat surface over the real
// features: the tags and profiles alice (the admin) and bob (a person) may
// launch with, and the channels each manages. bob holds the tags shared and
// bobs; secret and the profile opsbot's own tag are the admin's alone. alice
// owns the channel ui-a and bob ui-b, each defined by its owner's claim.
type peopleInChat struct {
	twoPeople
	chat  chatapi.Features
	store *channelConfigAPI
}

func newPeopleInChat(t *testing.T) peopleInChat {
	t.Helper()
	n := newTwoPeople(t)
	registered := []string{"shared", "bobs", "secret", "opsbot"}
	policy := access.TagPolicy{Person: func(name string) (bool, []string) {
		switch name {
		case "alice":
			return true, nil
		case "bob":
			return false, []string{"shared", "bobs"}
		}
		return false, nil
	}}

	dir := t.TempDir()
	for _, p := range []string{"researcher", "opsbot"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, p+".yaml"), []byte(chatProfileYAML), 0o600))
	}
	mgr := n.c.AgentFeature.Temps
	mgr.TagPolicy = policy
	mgr.Person = func(name string) bool { return name == "alice" || name == "bob" }
	mgr.Undefined = func(tags []string) (string, bool) {
		for _, t := range tags {
			if !slices.Contains(registered, t) {
				return t, true
			}
		}
		return "", false
	}
	mgr.LaunchProfiles = func() (*launch.Set, error) { return launch.LoadDir(dir) }

	pao, _ := channelNode(t, true)
	store := channelAPI(t, pao, nil)
	store.providers = map[string]adapter.Adapter{"free3": nil}
	store.senders = func(string, string) ([]string, error) { return []string{"4444"}, nil }
	ctx := context.Background()
	require.NoError(t, putIdentified(ctx, store, apitypes.ChannelConfigJSON{Name: "ui-a", Provider: "free1", Owner: "alice", Target: config.TargetPrivate}))
	require.NoError(t, putPersonal(ctx, store, apitypes.ChannelConfigJSON{Name: "ui-b", Provider: "free2", Owner: "bob", Target: config.TargetPrivate}))

	chat := n.c
	chat.CatalogFeature = catalog.Service{
		Tags: func() ([]apitypes.TagJSON, error) {
			var out []apitypes.TagJSON
			for _, t := range registered {
				out = append(out, apitypes.TagJSON{Name: t, Registered: true, Held: true})
			}
			return out, nil
		},
		Profiles: func(who access.Subject) ([]apitypes.LaunchProfileJSON, func(string) bool, error) {
			set, err := mgr.LaunchProfiles()
			if err != nil {
				return nil, nil, err
			}
			return []apitypes.LaunchProfileJSON{{Name: "opsbot", Backend: "claude-code", Account: "ops"}, {Name: "researcher", Backend: "claude-code"}}, mgr.LaunchableIn(who, set), nil
		},
		Policy: policy,
	}
	chat.ChannelFeature = chanconf.Service{Store: chatChannels{store}}
	return peopleInChat{twoPeople: n, chat: chat, store: store}
}

var (
	bobInChat = chatapi.Caller{Channel: "chat", By: chatapi.By{Person: "bob"}, OwnsAChannel: true}
	admin     = chatapi.Caller{Channel: "local", By: aliceAdmin}
)

func (p peopleInChat) run(c chatapi.Caller, text string) chatapi.Result {
	return chatapi.Run(context.Background(), p.chat, c, text)
}

// The admin and a person run the same chat commands, and each gets what their
// own surface gives them (#1143): the admin every agent, tag, profile and
// channel; the person their own agents, the tags they hold, the profiles they
// may launch and the channels they own. Another person's agent, channel or tag
// is refused, by the feature, not by the chat surface.
func TestAPersonAndTheAdminEachGetOnlyWhatTheirSurfaceGives(t *testing.T) {
	t.Run("agents", func(t *testing.T) {
		p := newPeopleInChat(t)
		// a named caller is listed their own agents, the admin too: only
		// the admin UI lists every agent (ADR-0160)
		all := p.run(admin, "/pao agents").Reply
		assert.Contains(t, all, "ant: stopped")
		assert.NotContains(t, all, "wasp", "bob's agent is not listed to alice in chat, admin or not")
		own := p.run(bobInChat, "/pao agents").Reply
		assert.Contains(t, own, "wasp: stopped")
		assert.NotContains(t, own, "ant", "alice's agent is not listed to bob")
	})

	t.Run("another person's agent", func(t *testing.T) {
		p := newPeopleInChat(t)
		assert.Equal(t, `no file "notes/a.md" for agent "ant" that you may have`, p.run(bobInChat, "/pao file ant notes/a.md").Reply)
		res := p.run(bobInChat, "/pao file wasp notes/a.md")
		require.NotNil(t, res.File, "bob reads from his own agent")
		require.NotNil(t, p.run(admin, "/pao file wasp notes/a.md").File, "the admin reaches bob's agent")
	})

	t.Run("tags", func(t *testing.T) {
		p := newPeopleInChat(t)
		assert.Equal(t, "tags you hold:\nshared\nbobs\nsecret\nopsbot", p.run(admin, "/pao tags").Reply)
		assert.Equal(t, "tags you hold:\nbobs\nshared", p.run(bobInChat, "/pao tags").Reply)
	})

	t.Run("a tag the person does not hold", func(t *testing.T) {
		p := newPeopleInChat(t)
		told := make(chan string, 1)
		c := bobInChat
		c.Later = func(_ context.Context, text string) { told <- text }
		before := len(p.r.reg.All())
		p.run(c, "/pao spawn researcher --tag secret")
		assert.Equal(t, "spawn from profile researcher failed: not found", <-told, "refused as a launch bob may not make")
		assert.Len(t, p.r.reg.All(), before, "nothing was launched")
	})

	t.Run("profiles", func(t *testing.T) {
		p := newPeopleInChat(t)
		all := p.run(admin, "/pao profiles").Reply
		assert.Contains(t, all, "opsbot: claude-code")
		assert.Contains(t, all, "researcher: claude-code")
		own := p.run(bobInChat, "/pao profiles").Reply
		assert.Equal(t, "profiles you may launch an agent from:\nresearcher: claude-code", own, "opsbot carries a tag bob does not hold")
	})

	t.Run("channels", func(t *testing.T) {
		p := newPeopleInChat(t)
		all := p.run(admin, "/pao channels").Reply
		for _, name := range []string{"mine:", "ui-a:", "ui-b:"} {
			assert.Contains(t, all, name)
		}
		own := p.run(bobInChat, "/pao channels").Reply
		assert.Contains(t, own, "ui-b: bob's, private on free2")
		assert.NotContains(t, own, "ui-a")
		assert.NotContains(t, own, "mine")
	})

	t.Run("another person's channel", func(t *testing.T) {
		p := newPeopleInChat(t)
		assert.Equal(t, `no channel "ui-a" of yours`, p.run(bobInChat, "/pao channel remove ui-a").Reply)
		assert.Equal(t, `the name "ui-a" is taken: choose another`, p.run(bobInChat, "/pao channel add ui-a free3 private").Reply)
		assert.Equal(t, "you may add a channel only for yourself", p.run(bobInChat, "/pao channel add new free3 private alice").Reply)

		res := p.run(bobInChat, "/pao channel add new free3 private")
		assert.True(t, res.Private, "the claim's token goes to bob alone")
		assert.Contains(t, res.Reply, "to define channel new, post this in its conversation")

		assert.Contains(t, p.run(bobInChat, "/pao channel remove ui-b").Reply, "channel ui-b is removed")
		assert.Contains(t, p.run(admin, "/pao channel remove ui-a").Reply, "channel ui-a is removed", "the admin removes anyone's")
		assert.Equal(t, "no channels you manage", p.run(bobInChat, "/pao channels").Reply)
	})

	t.Run("modes and menus", func(t *testing.T) {
		p := newPeopleInChat(t)
		assert.Equal(t, "wasp has no mode of its own, so it asks", p.run(bobInChat, "/pao mode wasp").Reply, "bob reads his own agent's mode (ADR-0160)")
		assert.NotContains(t, p.run(bobInChat, "/pao mode ant").Reply, "mode of its own", "and not alice's")
		assert.Equal(t, "wasp has no mode of its own, so it asks", p.run(admin, "/pao mode wasp").Reply)
		assert.Equal(t, "forbidden", p.run(bobInChat, "/pao choose p1 2").Reply, "menus stay the admin's")
	})
}

// tokenIn is the claim token a /pao channel add reply gives.
func tokenIn(t *testing.T, reply string) string {
	t.Helper()
	_, tok, ok := strings.Cut(reply, "/claim ")
	require.True(t, ok, reply)
	return tok
}

// A channel added through chat for a group or a topic is defined when its
// token is posted there: the claim lists the group its target needs, for a
// person's claim and the admin's open one alike.
func TestAGroupOrTopicChannelIsAddedThroughChat(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, line, conv string
		by               chatapi.Caller
	}{
		{"a person's group", "/pao channel add grp free3 -100123", "-100123", bobInChat},
		{"a person's topic", "/pao channel add top free3 -100124/42", "-100124/42", bobInChat},
		{"an open group", "/pao channel add grp free3 -100125", "-100125", admin},
		{"an open topic", "/pao channel add top free3 -100126/7", "-100126/7", admin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPeopleInChat(t)
			res := p.run(tc.by, tc.line)
			require.True(t, res.Private, res.Reply)
			name, err := p.store.Claim(ctx, comm.Claim{Provider: "free3", Conversation: tc.conv, Subject: "bob", Token: tokenIn(t, res.Reply)})
			require.NoError(t, err)
			l, err := p.store.List(ctx)
			require.NoError(t, err)
			i := slices.IndexFunc(l.Channels, func(c apitypes.ChannelConfigEntryJSON) bool { return c.Name == name })
			require.GreaterOrEqual(t, i, 0)
			ch := l.Channels[i]
			assert.Equal(t, "bob", ch.Owner)
			group, _, _ := strings.Cut(tc.conv, "/")
			require.Len(t, ch.Groups, 1)
			assert.Equal(t, group, ch.Groups[0].ID)
			assert.Equal(t, name, ch.Groups[0].Name)
			// a channel is a person's to change when they added it: the
			// admin's open claim makes bob its owner, not its author
			// (ADR-0160)
			if tc.by.Operator {
				assert.NotContains(t, p.run(bobInChat, "/pao channels").Reply, name+": bob's")
				assert.Empty(t, ch.AddedBy)
			} else {
				assert.Contains(t, p.run(bobInChat, "/pao channels").Reply, name+": bob's")
				assert.Equal(t, "bob", ch.AddedBy)
			}
		})
	}
}

// An error of a channel command is sent to the caller alone, also when asked
// in a group, and names no file on the node nor where in it.
func TestAChannelErrorIsPrivateAndNamesNoFile(t *testing.T) {
	p := newPeopleInChat(t)
	inGroup := admin
	inGroup.Channel = "chat"
	res := p.run(inGroup, "/pao channel remove mine")
	assert.True(t, res.Private)
	assert.Equal(t, `channel "mine" is defined in the configuration file, not the one pao manages; change it there`, res.Reply)

	res = p.run(bobInChat, "/pao channel add bad free3 -1/2/3")
	assert.True(t, res.Private)
	assert.Contains(t, res.Reply, refusedForChat, "what the configuration refused is told in fixed words")
	dir := filepath.Dir(p.store.path)
	assert.NotContains(t, res.Reply, dir, "no absolute path")
	assert.NotContains(t, res.Reply, "channels[", "no place in a file")
	assert.NotContains(t, res.Reply, ".yaml")
}

// A channel command whose configuration cannot be read is told so in fixed
// words: the error's own text names the configuration's path, here one with a
// space in it, and that is the admin's to read in the node's log.
func TestAChannelCommandNamesNoPathWhenTheConfigurationCannotBeRead(t *testing.T) {
	p := newPeopleInChat(t)
	dir := filepath.Join(t.TempDir(), "team data", "private")
	p.store.path = filepath.Join(dir, "pao.yaml")
	for _, line := range []string{"/pao channels", "/pao channel add mine free3 private", "/pao channel remove ui-b"} {
		for _, who := range []chatapi.Caller{bobInChat, admin} {
			res := p.run(who, line)
			assert.True(t, res.Private, line)
			assert.Contains(t, res.Reply, unreadableForChat, line)
			for _, part := range []string{"team data", "private/pao.yaml", "pao.yaml", dir} {
				assert.NotContains(t, res.Reply, part, line)
			}
		}
	}
}

// A profile directory that cannot be read is told to chat in fixed words, not
// the error's, which names the directory.
func TestProfilesNameNoPathWhenTheyCannotBeRead(t *testing.T) {
	p := newPeopleInChat(t)
	dir := "/srv/team data/profiles"
	p.c.AgentFeature.Temps.LaunchProfiles = func() (*launch.Set, error) {
		return nil, &os.PathError{Op: "open", Path: dir, Err: os.ErrPermission}
	}
	for _, who := range []chatapi.Caller{bobInChat, admin} {
		res := p.run(who, "/pao profiles")
		assert.True(t, res.Private)
		assert.Contains(t, res.Reply, "the profiles could not be read")
		assert.NotContains(t, res.Reply, "team data")
		assert.NotContains(t, res.Reply, "profiles:")
	}
}

const sharedLoginProfileYAML = `description: the admin's shared login
account: work
share_login: true
backend: codex
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
`

// /pao profiles lists the profiles and decides which a person may launch from
// one load of them: a profile replaced between two reads is never shown as
// one read gave it and allowed by what the other gave (#1143).
func TestProfilesAreListedAndAllowedFromOneLoad(t *testing.T) {
	p := newPeopleInChat(t)
	shared, open := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(shared, "helper.yaml"), []byte(sharedLoginProfileYAML), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(open, "helper.yaml"), []byte(strings.Replace(chatProfileYAML, "reads and reports", "helps anyone", 1)), 0o600))
	mgr := p.c.AgentFeature.Temps
	loads := 0
	// each read gives the other set: the shared-login helper, then the open one
	mgr.LaunchProfiles = func() (*launch.Set, error) {
		loads++
		if loads%2 == 1 {
			return launch.LoadDir(shared)
		}
		return launch.LoadDir(open)
	}
	p.chat.CatalogFeature.Profiles = compiledBackends().launchCatalogOf(mgr, func() core.Tools { return core.Tools{} })

	res := p.run(bobInChat, "/pao profiles")
	assert.Equal(t, 1, loads, "one load for the list and the decision")
	assert.NotContains(t, res.Reply, "helper", "the shared-login helper is not bob's to launch")
	assert.NotContains(t, res.Reply, "shared login")

	res = p.run(bobInChat, "/pao profiles")
	assert.Equal(t, 2, loads)
	assert.Contains(t, res.Reply, "helper")
	assert.Contains(t, res.Reply, "helps anyone")
	assert.NotContains(t, res.Reply, "shared login")
}
