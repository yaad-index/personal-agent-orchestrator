package daemon

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/streams"
)

// replacedAfterLookup is a lookup of reg that, the first time it finds name,
// answers with the agent found and then kills it and registers successor
// under the same name: the agent a feature decided on is gone by the time it
// acts.
func replacedAfterLookup(t *testing.T, reg *registry.Registry, name string, successor core.Profile) reach.Lookup {
	var once sync.Once
	return func(n string) (core.Profile, core.State, bool) {
		p, st, ok := reg.Lookup(n)
		if ok && n == name {
			once.Do(func() {
				require.NoError(t, reg.Remove(name))
				require.NoError(t, reg.AddTemp(successor, registry.TempInfo{}))
			})
		}
		return p, st, ok
	}
}

// A binding is decided for one agent. If another is registered under its name
// before the binding is kept, the successor is not bound to the channel the
// caller was allowed for the first (#1142).
func TestAStreamDecidedForOneAgentIsNotBoundToItsSuccessor(t *testing.T) {
	r := newStreamRig(t)
	bobs := core.Profile{Name: "bee", User: "bob", Transcript: core.Transcript{Format: "claude-code", Path: r.transcript}}
	s := streams.Service{
		Agents:  reach.Agents{Lookup: replacedAfterLookup(t, r.reg, "bee", bobs)},
		Control: streamBackend{streams: r.sc},
		Owners:  reach.Owners{Channels: []config.Channel{{Name: "chat", Owner: "alice"}}, Node: "alice"},
	}

	err := s.SetStream(t.Context(), reach.Admin, "bee", "chat", 2)
	require.ErrorIs(t, err, apitypes.ErrNotFound, "the agent decided on is gone")
	_, bound := r.layer.Bound("bee")
	assert.False(t, bound, "bob's agent is not bound to alice's channel")
	assert.Empty(t, r.sc.saved.all(), "and no binding is kept for it")
	p, _, _ := r.reg.Lookup("bee")
	assert.Equal(t, "bob", p.User, "the successor is there")
}

// A watch reads the transcript of the agent the caller was found to reach,
// never that of another registered under its name since (#1142).
func TestAWatchReadsTheAgentDecidedOnNotItsSuccessor(t *testing.T) {
	r := newStreamRig(t)
	alices, _, _ := r.reg.Lookup("bee")
	bobs := core.Profile{Name: "bee", User: "bob", Transcript: core.Transcript{Format: "claude-code", Path: "/bobs/transcript"}}
	w := newWatcher(time.Millisecond)
	w.formats = compiledBackends().formats
	var resolved []core.Profile
	w.resolve = func(p core.Profile) (core.Profile, error) {
		resolved = append(resolved, p)
		return p, errors.New("stop here")
	}
	s := streams.Service{
		Agents:  reach.Agents{Lookup: replacedAfterLookup(t, r.reg, "bee", bobs)},
		Control: streamBackend{streams: r.sc, watcher: w},
		Owners:  reach.Owners{Node: "alice"},
	}

	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	err := s.Watch(ctx, reach.Admin, "bee", 1, 0, func() {}, func(apitypes.WatchLineJSON) error { return nil })
	require.Error(t, err)
	require.Len(t, resolved, 1)
	assert.Equal(t, "alice", resolved[0].User, "the transcript resolved is the one of the agent decided on")
	assert.Equal(t, alices.Transcript.Path, resolved[0].Transcript.Path)
	p, _, _ := r.reg.Lookup("bee")
	assert.Equal(t, "bob", p.User, "the successor is there")
}
