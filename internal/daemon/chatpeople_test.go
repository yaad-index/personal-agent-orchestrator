package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/catalog"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chanconf"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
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
	chat chatapi.Features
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
	for _, c := range []apitypes.ChannelConfigJSON{
		{Name: "ui-a", Provider: "free1", Owner: "alice", Target: config.TargetPrivate},
		{Name: "ui-b", Provider: "free2", Owner: "bob", Target: config.TargetPrivate},
	} {
		require.NoError(t, putIdentified(ctx, store, c))
	}

	chat := n.c
	chat.CatalogFeature = catalog.Service{
		Tags: func() ([]apitypes.TagJSON, error) {
			var out []apitypes.TagJSON
			for _, t := range registered {
				out = append(out, apitypes.TagJSON{Name: t, Registered: true, Held: true})
			}
			return out, nil
		},
		Profiles: func() ([]apitypes.LaunchProfileJSON, error) {
			return []apitypes.LaunchProfileJSON{{Name: "opsbot", Backend: "claude-code", Account: "ops"}, {Name: "researcher", Backend: "claude-code"}}, nil
		},
		Policy: policy, Launchable: mgr.Launchable,
	}
	chat.ChannelFeature = chanconf.Service{Store: store}
	return peopleInChat{twoPeople: n, chat: chat}
}

var bobInChat = chatapi.Caller{Channel: "chat", By: chatapi.By{Person: "bob"}, OwnsAChannel: true}

func (p peopleInChat) run(c chatapi.Caller, text string) chatapi.Result {
	return chatapi.Run(context.Background(), p.chat, c, text)
}

// The admin and a person run the same chat commands, and each gets what their
// own surface gives them (#1143): the admin every agent, tag, profile and
// channel; the person their own agents, the tags they hold, the profiles they
// may launch and the channels they own. Another person's agent, channel or tag
// is refused, by the feature, not by the chat surface.
func TestAPersonAndTheAdminEachGetOnlyWhatTheirSurfaceGives(t *testing.T) {
	admin := chatapi.Caller{Channel: "local", By: aliceAdmin}

	t.Run("agents", func(t *testing.T) {
		p := newPeopleInChat(t)
		all := p.run(admin, "/pao agents").Reply
		assert.Contains(t, all, "ant: running")
		assert.Contains(t, all, "wasp: running")
		own := p.run(bobInChat, "/pao agents").Reply
		assert.Contains(t, own, "wasp: running")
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
		assert.Equal(t, "spawn from profile researcher failed: no agent you may reach", <-told, "refused as a launch bob may not make")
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

	t.Run("admin only", func(t *testing.T) {
		p := newPeopleInChat(t)
		assert.Equal(t, "forbidden", p.run(bobInChat, "/pao mode wasp").Reply, "modes are the admin's, even on bob's own agent")
		assert.Equal(t, "wasp has no mode of its own, so it asks", p.run(admin, "/pao mode wasp").Reply)
		assert.Equal(t, "forbidden", p.run(bobInChat, "/pao choose p1 2").Reply)
	})
}
