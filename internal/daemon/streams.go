package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

const (
	// maxHeld bounds what a paused view keeps. Past it the oldest are dropped and
	// the viewer is told how many on resume: the transcript on disk still has them,
	// and a backtrack shows them again.
	maxHeld = 1000
	// defaultBacktrack and maxBacktrack bound the window a backtrack re-renders.
	defaultBacktrack = 20
	maxBacktrack     = 200
)

// errViewer is a view control from someone other than the viewer the stream is for.
var errViewer = errors.New("the stream is for another viewer")

// view is what a node holds about how one agent's output is shown to a viewer
// (ADR-0008 point 3): the level it is rendered at, whose view it is, and what a
// pause is holding back.
type view struct {
	// delivery pins the binding during a resume or backtrack. Live output
	// can still join the pause while a channel is slow.
	delivery sync.RWMutex
	resume   sync.Mutex
	level    int
	viewer   string
	paused   bool
	held     []core.Message
	// dropped counts messages a full pause let go of.
	dropped int
}

// views holds the view of each agent that has one.
type views struct {
	mu sync.Mutex
	m  map[string]*view
}

func newViews() *views { return &views{m: map[string]*view{}} }

// level is the level the agent's output is rendered at: its own if one was set,
// otherwise def.
func (v *views) level(name string, def int) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	if w, ok := v.m[name]; ok && w.level > 0 {
		return w.level
	}
	return def
}

// hold keeps m instead of sending it when the agent's view is paused.
func (v *views) hold(name string, m core.Message) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	w, ok := v.m[name]
	if !ok || !w.paused {
		return false
	}
	if len(w.held) >= maxHeld {
		w.held = w.held[1:]
		w.dropped++
	}
	w.held = append(w.held, m)
	return true
}

// info returns the level and viewer set for the agent, if any.
func (v *views) info(name string) (level int, viewer string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if w, ok := v.m[name]; ok {
		return w.level, w.viewer
	}
	return 0, ""
}

// lockBinding waits for the current viewer's sends before changing where
// the layer routes output. Never wait for a channel under the shared lock.
func (v *views) lockBinding(agent string) func() {
	for {
		v.mu.Lock()
		w := v.get(agent)
		v.mu.Unlock()
		w.delivery.Lock()
		if v.current(agent, w) {
			return w.delivery.Unlock
		}
		w.delivery.Unlock()
	}
}

func (v *views) current(agent string, w *view) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.m[agent] == w
}

// get runs under v.mu.
func (v *views) get(agent string) *view {
	if v.m[agent] == nil {
		v.m[agent] = &view{}
	}
	return v.m[agent]
}

// drop forgets the agent's view.
func (v *views) drop(name string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.m, name)
}

// bindings is the layer's channel binding with the view dropped when a binding is
// let go, so a name spawned again does not inherit a level, a pause or a kept
// binding.
type bindings struct {
	*comm.Layer
	views *views
	saved *savedStreams
}

// Bind also invalidates a view created between the old worker's Unbind
// and its removal from the registry.
func (b bindings) Bind(agent, channel string) error {
	unlock := b.views.lockBinding(agent)
	defer unlock()
	if err := b.Layer.Bind(agent, channel); err != nil {
		return err
	}
	b.views.drop(agent)
	return nil
}

func (b bindings) Unbind(agent string) {
	unlock := b.views.lockBinding(agent)
	defer unlock()
	b.Layer.Unbind(agent)
	b.views.drop(agent)
	if err := b.saved.forget(agent); err != nil {
		slog.Warn("stream binding could not be dropped", "agent", agent, "error", err)
	}
}

// streamControl is what binds an agent's output to a channel, sets how it is
// rendered, and carries a viewer's pause, resume and backtrack.
type streamControl struct {
	formats transcriptReaders
	// resolve derives the transcript path an agent is read at; nil keeps the stored one.
	resolve func(core.Profile) (core.Profile, error)
	layer   *comm.Layer
	reg     *registry.Registry
	views   *views
	// send is how a held message finally goes out: as the agent's own output.
	send func(ctx context.Context, agent string, m core.Message) error
	// level is the node's default level.
	level int
	// saved keeps the bindings across a restart; nil keeps none.
	saved *savedStreams
	// owners says whose each channel is: a stream kept from before that binds
	// an agent not of its channel's owner's user is dropped at start (ADR-0128
	// point 3). Unset, nothing is dropped for it.
	owners *owners
}

func (c *streamControl) profile(name string) (core.Profile, error) {
	for _, a := range c.reg.All() {
		if a.Profile.Name == name {
			return a.Profile, nil
		}
	}
	return core.Profile{}, fmt.Errorf("%w: no agent %q on this node", temp.ErrNotFound, name)
}

// taskOutput checks a stream without making the worker a channel default.
func (c *streamControl) taskOutput(user, channel string) error {
	if c.owners == nil {
		return reach.ErrNoPerson
	}
	owner, ok := c.owners.Channel(channel)
	if !ok || owner != user || !c.layer.HasChannel(channel) {
		return fmt.Errorf("no channel %q", channel)
	}
	return nil
}

// SetStream binds the agent's output to channel, rendered at level for viewer. An
// empty channel clears the binding and the view with it: the output goes to every
// channel again at the node's level, and what a pause held is let go. It changes
// nothing unless the agent is still the instance given: a binding decided for
// one agent is not applied to another registered under its name since.
func (c *streamControl) SetStream(agent string, instance uint64, channel string, level int, viewer string) error {
	c.views.mu.Lock()
	if _, err := c.profile(agent); err != nil {
		c.views.mu.Unlock()
		return err
	}
	w := c.views.get(agent)
	c.views.mu.Unlock()
	if level < 0 {
		return fmt.Errorf("%w: level %d is below 0", temp.ErrBadRequest, level)
	}
	// A request queued for the previous binding cannot change its successor.
	w.delivery.Lock()
	defer w.delivery.Unlock()
	if !c.views.current(agent, w) {
		return errViewer
	}
	// Checked under the binding's lock, which a kill's unbind waits for. A
	// kill unbinds before it removes the agent, so a call that takes the lock
	// between the two still finds the agent and keeps a binding for it, which
	// then outlives it. That window is narrow and predates the instance check;
	// what the check rules out is a binding landing on a successor.
	if now, ok := c.reg.Instance(agent); !ok || now != instance {
		return fmt.Errorf("%w: no agent %q on this node", temp.ErrNotFound, agent)
	}
	if channel == "" {
		if err := c.saved.forget(agent); err != nil {
			return err
		}
		c.layer.Unbind(agent)
		c.views.mu.Lock()
		delete(c.views.m, agent)
		c.views.mu.Unlock()
		return nil
	}
	if !c.layer.HasChannel(channel) {
		return fmt.Errorf("%w: no channel %q", temp.ErrBadRequest, channel)
	}
	b := savedStream{Channel: channel, Level: level, Viewer: viewer}
	if err := c.saved.set(agent, b); err != nil {
		return err
	}
	c.apply(agent, b)
	return nil
}

// apply binds the agent's output as b says. A new binding is a new view: nothing
// paused carries over to it.
func (c *streamControl) apply(agent string, b savedStream) {
	// The channel is known to exist: Bind cannot fail.
	_ = c.layer.Bind(agent, b.Channel)
	c.views.mu.Lock()
	defer c.views.mu.Unlock()
	c.views.m[agent] = &view{level: b.Level, viewer: b.Viewer}
}

// check runs under c.views.mu. It selects the agent's view only while the
// agent is still the instance the caller was found to reach: a view control
// decided for one agent never lands on another registered under its name
// since, whose fresh view has no viewer yet.
func (c *streamControl) check(agent string, instance uint64, viewer string) (*view, error) {
	if now, ok := c.reg.Instance(agent); !ok || now != instance {
		return nil, fmt.Errorf("%w: no agent %q on this node", temp.ErrNotFound, agent)
	}
	// View selects the bound viewer up front. Recheck in case the binding changed.
	w := c.views.get(agent)
	if w.viewer != "" && viewer != w.viewer {
		return nil, fmt.Errorf("%w: %q's stream of %q is for %q", errViewer, agent, agent, w.viewer)
	}
	return w, nil
}

// Pause holds the agent's output back from the view. The agent keeps working and the
// transcript keeps growing.
func (c *streamControl) Pause(agent string, instance uint64, viewer string) error {
	c.views.mu.Lock()
	defer c.views.mu.Unlock()
	w, err := c.check(agent, instance, viewer)
	if err != nil {
		return err
	}
	w.paused = true
	return nil
}

// Resume sends what the pause held, in order, then lets live output through. Output
// that arrives while the held part is going out is held too and goes after it, so
// the order is the agent's.
func (c *streamControl) Resume(ctx context.Context, agent string, instance uint64, viewer string) error {
	c.views.mu.Lock()
	w, err := c.check(agent, instance, viewer)
	if err != nil {
		c.views.mu.Unlock()
		return err
	}
	c.views.mu.Unlock()
	w.resume.Lock()
	defer w.resume.Unlock()
	for {
		c.views.mu.Lock()
		if c.views.m[agent] != w {
			c.views.mu.Unlock()
			return errViewer
		}
		if w.dropped == 0 && len(w.held) == 0 {
			w.paused = false
			c.views.mu.Unlock()
			return nil
		}
		d, batch := w.dropped, w.held
		w.dropped, w.held = 0, nil
		c.views.mu.Unlock()
		if d > 0 {
			err := c.views.deliver(agent, w, func() error {
				return c.notice(ctx, agent, fmt.Sprintf("%d earlier message(s) were not kept while the view was paused; a backtrack shows them again", d))
			})
			if err != nil {
				c.putBack(w, batch, d)
				return err
			}
		}
		for i, m := range batch {
			if err := c.views.deliver(agent, w, func() error { return c.send(ctx, agent, m) }); err != nil {
				c.putBack(w, batch[i:], 0)
				return err
			}
		}
	}
}

// Pin only one send. A binding change need not wait for a busy agent's
// entire backlog, and the next send must still belong to this view.
func (v *views) deliver(agent string, w *view, send func() error) error {
	w.delivery.RLock()
	defer w.delivery.RUnlock()
	if !v.current(agent, w) {
		return errViewer
	}
	return send()
}

// putBack returns what a failed resume did not send to the front of what the view
// holds, so a retry sends it, in order, before anything that arrived since. The view
// stays paused.
func (c *streamControl) putBack(w *view, unsent []core.Message, dropped int) {
	c.views.mu.Lock()
	defer c.views.mu.Unlock()
	w.dropped += dropped
	w.held = append(append([]core.Message(nil), unsent...), w.held...)
	if over := len(w.held) - maxHeld; over > 0 {
		w.held = w.held[over:]
		w.dropped += over
	}
}

// notice shows the viewer a message of pao's: to each operator privately on the
// channel the agent is bound to, or, when it is not bound, to each operator on
// the one channel pao reaches them on (ADR-0081), which is a group only where
// they chose one.
func (c *streamControl) notice(ctx context.Context, agent, text string) error {
	m := core.Message{Sender: core.Pao, Text: text}
	if ch, ok := c.layer.Bound(agent); ok {
		_, err := c.layer.NotifyOperatorsOn(ctx, ch, m)
		return err
	}
	// What a view says answers the viewer's own action: it is no notice
	// (ADR-0148), and always shows.
	_, err := c.layer.NotifyOperators(ctx, core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Text: text})
	return err
}

// Backtrack re-renders the last entries of the agent's transcript that are visible
// at level, for the viewer alone. The level changes only what is shown: the
// transcript is read as it is on disk (ADR-0008 points 3 and 4).
func (c *streamControl) Backtrack(ctx context.Context, agent string, instance uint64, viewer string, level, entries int) error {
	c.views.mu.Lock()
	w, err := c.check(agent, instance, viewer)
	c.views.mu.Unlock()
	if err != nil {
		return err
	}
	// The transcript read is of the instance checked, not of a successor.
	p, now, ok := c.reg.Registration(agent)
	if !ok || now != instance {
		return fmt.Errorf("%w: no agent %q on this node", temp.ErrNotFound, agent)
	}
	switch {
	case level < 1:
		return fmt.Errorf("%w: a backtrack names the level to show, at least 1", temp.ErrBadRequest)
	case entries < 0 || entries > maxBacktrack:
		return fmt.Errorf("%w: a backtrack shows at most %d entries", temp.ErrBadRequest, maxBacktrack)
	}
	if entries == 0 {
		entries = defaultBacktrack
	}
	rd, ok := c.formats.lookup(p.Transcript.Format)
	if !ok {
		return fmt.Errorf("%w: agent %q has no transcript format this node reads", temp.ErrBadRequest, agent)
	}
	if c.resolve != nil {
		rp, err := c.resolve(p)
		if err != nil {
			slog.Warn("transcript path could not be resolved, not replaying", "agent", agent, "error", err)
			return fmt.Errorf("%w: agent %q: %v", temp.ErrNotFound, agent, err)
		}
		p = rp
	}
	all, err := mirror.Replay(expandPath(p.Transcript.Path), rd)
	if err != nil {
		return fmt.Errorf("%w: agent %q has no transcript to replay: %v", temp.ErrNotFound, agent, err)
	}
	levels := p.EffectiveLevels()
	var lines []string
	for _, e := range all {
		if text, ok := render(e, levels, level); ok {
			lines = append(lines, text)
		}
	}
	if len(lines) > entries {
		lines = lines[len(lines)-entries:]
	}
	text := fmt.Sprintf("%s, the last %d entr(ies) at level %d:\n%s", agent, len(lines), level, strings.Join(lines, "\n"))
	if len(lines) == 0 {
		text = fmt.Sprintf("%s: nothing to show at level %d yet", agent, level)
	}
	return c.views.deliver(agent, w, func() error { return c.notice(ctx, agent, text) })
}
