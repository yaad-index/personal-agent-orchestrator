package daemon

import (
	"context"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/streams"
)

// locateFor checks that who may do act on the agent name of reg. A caller
// denied access sees the same result as for a missing agent.
func locateFor(auth access.Authorizer, who access.Subject, act access.Action, reg *registry.Registry, name string) error {
	return reach.Agents{Auth: auth, Lookup: reg.Lookup}.Agent(who, act, name)
}

// streamBackend is the node's stream mechanism the stream feature drives
// (streams.Control), its errors translated for the API.
type streamBackend struct {
	streams *streamControl
	watcher *watcher
}

var _ streams.Control = streamBackend{}

func newStreamAPI(auth access.Authorizer, sc *streamControl, w *watcher, o owners) streams.Service {
	return streams.Service{Agents: reach.Agents{Auth: auth, Lookup: sc.reg.Lookup}, Control: streamBackend{streams: sc, watcher: w}, Owners: o}
}

func (b streamBackend) Bound(agent string) (string, bool) { return b.streams.layer.Bound(agent) }

func (b streamBackend) OneOffOutput(agent, user, channel string) error {
	if v, ok := b.streams.reg.TempOf(agent); ok && v.Info.OneOff {
		return b.streams.taskOutput(user, channel)
	}
	return nil
}

func (b streamBackend) Instance(agent string) (uint64, bool) { return b.streams.reg.Instance(agent) }

func (b streamBackend) SetStream(agent string, instance uint64, channel string, level int, by string) error {
	return translate(b.streams.SetStream(agent, instance, channel, level, by))
}

func (b streamBackend) ViewedBy(agent string) string {
	_, bound := b.streams.views.info(agent)
	return bound
}

func (b streamBackend) Pause(agent string, instance uint64, viewer string) error {
	return translate(b.streams.Pause(agent, instance, viewer))
}

func (b streamBackend) Resume(ctx context.Context, agent string, instance uint64, viewer string) error {
	return translate(b.streams.Resume(ctx, agent, instance, viewer))
}

func (b streamBackend) Backtrack(ctx context.Context, agent string, instance uint64, viewer string, level, entries int) error {
	return translate(b.streams.Backtrack(ctx, agent, instance, viewer, level, entries))
}

func (b streamBackend) Watch(ctx context.Context, who access.Subject, p core.Profile, level, entries int, opened func(), emit func(apitypes.WatchLineJSON) error) error {
	return translate(b.watcher.watch(ctx, who, p, level, entries, opened, func(l watchLine) error {
		out := apitypes.WatchLineJSON{Text: l.text, History: l.history}
		if !l.time.IsZero() {
			out.Time = l.time.Format(time.RFC3339Nano)
		}
		return emit(out)
	}))
}
