package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// taskAPI translates requests for the task service, which checks access.
type taskAPI struct {
	svc *task.Service
	// live, when set, says whether a task's assignee has gone quiet.
	live task.Liveness
}

// view is a task as the channel serves it, marked stalled while its assignee
// is working it and has gone quiet.
func (a taskAPI) view(t task.Task, folder string) apitypes.TaskJSON {
	j := apitypes.TaskJSON{Task: t, Folder: folder}
	j.Task, j.Stalled = t.WithLiveness(a.live)
	return j
}

var _ adminapi.TasksAPI = taskAPI{}

func (a taskAPI) Create(ctx context.Context, who access.Subject, n apitypes.NewTaskJSON) (apitypes.TaskJSON, error) {
	t, err := a.svc.Create(ctx, who, task.New{OutputChannel: n.OutputChannel, Title: n.Title, Description: n.Description, Done: n.Done, How: n.How, Profile: n.Profile, Tags: n.Tags, Parent: n.Parent, Attachments: n.Attachments, StillAsk: n.StillAsk, Priority: n.Priority, Draft: n.Draft})
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	return apitypes.TaskJSON{Task: t, Folder: task.FolderOpen}, nil
}

func (a taskAPI) List(ctx context.Context, who access.Subject) ([]apitypes.TaskJSON, error) {
	es, err := a.svc.List(ctx, who)
	var out []apitypes.TaskJSON
	for _, e := range es {
		out = append(out, a.view(e.Task, e.Folder))
	}
	return out, err
}

func (a taskAPI) Get(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error) {
	e, err := a.svc.Get(ctx, who, id)
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	return a.view(e.Task, e.Folder), nil
}

func (a taskAPI) Cancel(ctx context.Context, who access.Subject, id, reason string) (apitypes.TaskJSON, error) {
	t, err := a.svc.Cancel(ctx, who, id, reason)
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	return apitypes.TaskJSON{Task: t, Folder: task.FolderArchive}, nil
}

func (a taskAPI) Resume(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error) {
	t, err := a.svc.Resume(ctx, who, id)
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	return apitypes.TaskJSON{Task: t, Folder: task.FolderOpen}, nil
}

func (a taskAPI) Retry(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error) {
	t, err := a.svc.Retry(ctx, who, id)
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	return apitypes.TaskJSON{Task: t, Folder: task.FolderOpen}, nil
}

func (a taskAPI) Dismiss(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error) {
	t, err := a.svc.Dismiss(ctx, who, id, a.live)
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	folder := task.FolderOpen
	if t.Status.Terminal() {
		folder = task.FolderArchive
	}
	return a.view(t, folder), nil
}

func (a taskAPI) Comment(ctx context.Context, who access.Subject, id, text string) (apitypes.TaskJSON, error) {
	return entry(a.svc.Comment(ctx, who, id, text))
}

func (a taskAPI) Edit(ctx context.Context, who access.Subject, id string, e apitypes.EditTaskJSON) (apitypes.TaskJSON, error) {
	return entry(a.svc.EditTask(ctx, who, id, task.Edit{Title: e.Title, Description: e.Description, Done: e.Done, How: e.How, Profile: e.Profile, Tags: e.Tags}))
}

func (a taskAPI) Release(ctx context.Context, who access.Subject, id, reason string) (apitypes.TaskJSON, error) {
	return entry(a.svc.Release(ctx, who, id, reason))
}

func (a taskAPI) Accept(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error) {
	return entry(a.svc.Accept(ctx, who, id))
}

func (a taskAPI) Reject(ctx context.Context, who access.Subject, id, reason string) (apitypes.TaskJSON, error) {
	t, err := a.svc.Reject(ctx, who, id, reason)
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	return apitypes.TaskJSON{Task: t, Folder: task.FolderArchive}, nil
}

func (a taskAPI) SetPriority(ctx context.Context, who access.Subject, id, priority string) (apitypes.TaskJSON, error) {
	return entry(a.svc.SetPriority(ctx, who, id, priority))
}

func (a taskAPI) Promote(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error) {
	return entry(a.svc.Promote(ctx, who, id))
}

// entry is a task that is not over, as the local channel serves it.
func entry(t task.Task, err error) (apitypes.TaskJSON, error) {
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	return apitypes.TaskJSON{Task: t, Folder: task.FolderOpen}, nil
}

// taskSessions runs only on the dispatch loop. A sibling window can keep
// the session alive after the agent exits. Leave it for the operator and
// exclude that name until the session disappears or the agent restarts.
type taskSessions struct {
	life     lifecycle
	exited   func(context.Context, string) bool
	release  func(context.Context, string) bool
	remnants map[string]bool
}

func (s *taskSessions) unavailable(ctx context.Context, name string) bool {
	if !s.remnants[name] {
		return false
	}
	if _, state, ok := s.life.reg.Lookup(name); ok && state != core.Running {
		if !s.life.plane.Gone(ctx, name) {
			return true
		}
		// Finish deferred cleanup under the same lock as a fresh launch.
		if !s.gone(ctx, name) || s.remnants[name] {
			return true
		}
	}
	delete(s.remnants, name)
	return false
}

func (s *taskSessions) gone(ctx context.Context, name string) bool {
	if !s.exited(ctx, name) {
		return false
	}
	// A task-owned one-off has its own removal and harvest path.
	if v, ok := s.life.reg.TempOf(name); ok && v.Info.OneOff {
		return true
	}
	// A launch may have replaced the agent during the first probe.
	gone := false
	err := s.life.router.WithLaunchLock(name, func() error {
		if !s.exited(ctx, name) {
			return nil
		}
		gone = true
		p, state, ok := s.life.reg.Lookup(name)
		if !ok {
			return nil
		}
		if state == core.Running || s.remnants[name] {
			if s.release(ctx, name) {
				delete(s.remnants, name)
			} else {
				s.remnants[name] = true
			}
		}
		if state == core.Running {
			return s.life.stopped(p)
		}
		return nil
	})
	if err != nil {
		slog.Warn("could not update an exited agent", "agent", name, "error", err)
	}
	return gone
}

// taskFleet is the node's agents as dispatch sees them: this node's agents.
type taskFleet struct {
	// unavailable excludes surviving sessions whose original pane has exited.
	unavailable func(string) bool
	reg         *registry.Registry
	// turns delivers pao's message about a task, starting the agent's turn
	// for the task's owner (ADR-0088).
	turns taskTurns
}

// taskTurns delivers pao's message about a task of owner's to an agent.
type taskTurns interface {
	DeliverForTask(ctx context.Context, p core.Profile, m core.Message, owner access.Subject) []route.Result
}

func (f taskFleet) Candidates() []task.Candidate {
	var out []task.Candidate
	for _, a := range f.reg.All() {
		p := a.Profile
		if f.unavailable != nil && f.unavailable(p.Name) {
			continue
		}
		out = append(out, task.Candidate{Profile: p.TemplateName, Name: p.Name, Tags: p.Tags, Account: p.Account, Budget: p.Budget, Running: a.State == core.Running, OneOff: a.Info.OneOff})
	}
	return out
}

// Deliver delivers pao's message about a task of owner's to agent. What the
// agent says to it is for the owner, not for whatever conversation spoke to
// it last (ADR-0088). An owner that is not a subject is no one's: the task is
// then the operators'.
func (f taskFleet) Deliver(ctx context.Context, agent, owner, text string) error {
	p, _, ok := f.reg.Lookup(agent)
	if !ok {
		return fmt.Errorf("agent %q is not registered", agent)
	}
	who, err := access.ParseSubject(owner)
	if err != nil {
		who = access.Operator
	}
	for _, r := range f.turns.DeliverForTask(ctx, p, core.Message{Sender: task.Pao, Text: text}, who) {
		if r.Err != nil {
			return r.Err
		}
	}
	return nil
}

// taskOneOffs spawns and kills the agents pao starts for tasks,
// through the agent manager, with the task's owner as requester: the
// access matrix and the gate judge each as the owner's own spawn or kill.
type taskOneOffs struct {
	nb  nodeBackends
	mgr *temp.Manager
	// egress puts each one-off behind the egress plane; orch says which
	// secrets are injected; warn tells the operators a one-off runs
	// unconfined.
	egress *egress.Plane
	orch   config.Orchestrator
	warn   func(string)
	// quiet is how long a removed transcript must stay gone, and poll how
	// often that is checked; zero is 3s and 100ms.
	quiet, poll time.Duration
	// statFn replaces os.Lstat in the stay-gone loop, for tests.
	statFn func(string) (fs.FileInfo, error)
}

func (o taskOneOffs) LaunchProfiles() []task.Profile {
	set, err := o.mgr.LaunchProfiles()
	if err != nil {
		slog.Warn("dispatch: profiles could not be read", "error", err)
		return nil
	}
	for _, f := range set.Failed() {
		slog.Warn("dispatch: a profile file is left out", "error", f.Err)
	}
	var out []task.Profile
	for _, n := range set.Names() {
		r, _ := set.Get(n)
		out = append(out, task.Profile{Name: n, Account: r.Account, Budget: r.Budget, Checkouts: r.Fresh.Git != nil && r.Fresh.Git.Dir != ""})
	}
	return out
}

func (o taskOneOffs) Spawn(ctx context.Context, owner access.Subject, profile, secret, checkout, channel string, tags []string, starting func(string)) (worker core.Profile, err error) {
	if channel == "" {
		channel = "local"
	}
	req := temp.SpawnRequest{Profile: profile, Requester: owner, Channel: channel, OneOff: true, Tags: tags, Checkout: checkout}
	if owner.Kind == access.KindPerson {
		req.Requester, req.User = access.Operator, owner.Name
	}
	// The agent's name is chosen first, so its egress and its secret are in
	// place before it starts: its environment is made once, at launch.
	name, err := oneOffName(profile)
	if err != nil {
		return core.Profile{}, err
	}
	req.Name = name
	starting(name)
	if o.egress != nil {
		switch err := o.egress.Register(name); {
		case errors.Is(err, egress.ErrUnconfined):
			if o.warn != nil {
				o.warn(fmt.Sprintf("one-off %s runs unconfined, with the node's open network: %v", name, err))
			}
		case err != nil:
			return core.Profile{}, err
		}
		defer func() {
			if err != nil {
				_ = o.egress.Stop(name)
			}
		}()
	}
	// A task's channel binds output only, leaving its input agent alone.
	p, err := o.mgr.Spawn(ctx, req)
	if err != nil {
		if p.Name != "" {
			// Registered but not ready: it cannot take the task, so it goes.
			_, _ = o.mgr.Kill(ctx, temp.KillRequest{Name: p.Name, Requester: owner, NoReport: true})
		}
		return core.Profile{}, err
	}
	return p, nil
}

// Forget removes a killed one-off's transcript, the backend's record of its
// session, and confirms it is gone (ADR-0037 point 3). It removes only a path
// that is the agent's own: its working directory or something in it, or the
// directory the coding-agent harness keeps for sessions started there. A path
// it will not remove, an unexpectedly missing transcript, or one still there after
// removal, is an error, never passed over.
func (o taskOneOffs) Forget(agent, transcript string) error {
	if transcript == "" {
		return errors.New("no transcript path was recorded for it")
	}
	workdir := o.mgr.Workdirs.Dir(agent)
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("the node user's home: %w", err)
	}
	clean := filepath.Clean(transcript)
	inWorkdir := strings.HasPrefix(clean, filepath.Clean(workdir)+string(filepath.Separator))
	var own []string
	for _, name := range slices.Sorted(maps.Keys(o.nb.Backends)) {
		adapter := o.nb.Backends[name]
		tr, ok := adapter.(backend.Transcripter)
		if !ok {
			continue
		}
		path := tr.TranscriptDir(home, core.Profile{Name: agent, Workdir: workdir})
		own = append(own, path)
		if _, private := adapter.(backend.ProvisionedLogin); private && clean == path {
			// Kill releases private state after checking ownership. Never
			// delete a replacement session just because its name matches.
			_, err := os.Lstat(clean)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			return fmt.Errorf("private profile state still exists at %s", clean)
		}
	}
	if !slices.Contains(own, clean) && !inWorkdir {
		return fmt.Errorf("%s is not the agent's own transcript (neither %s nor under its working directory), so it is not removed", clean, strings.Join(own, " nor "))
	}
	if _, err := os.Lstat(clean); errors.Is(err, fs.ErrNotExist) {
		if inWorkdir {
			// Kept in the working directory, it went when the kill removed that.
			return nil
		}
		return fmt.Errorf("no transcript at %s, where its backend keeps one", clean)
	} else if err != nil {
		return err
	}
	// The harness may write its session's last record as it exits, just after
	// the kill, which would bring the directory back: it is removed again
	// whenever it comes back, until it has stayed gone for a while.
	quiet, poll := o.quiet, o.poll
	if quiet <= 0 {
		quiet = 3 * time.Second
	}
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}
	deadline := time.Now().Add(4 * quiet)
	gone := time.Time{}
	for {
		// Bounded on every pass, whichever way the last one went, so a backend
		// that keeps writing cannot keep this going.
		if time.Now().After(deadline) {
			return fmt.Errorf("%s kept coming back after removing it", clean)
		}
		if _, err := o.stat(clean); errors.Is(err, fs.ErrNotExist) {
			if gone.IsZero() {
				gone = time.Now()
			}
			if time.Since(gone) >= quiet {
				return nil
			}
		} else {
			gone = time.Time{}
			if err := os.RemoveAll(clean); err != nil {
				return err
			}
		}
		time.Sleep(poll)
	}
}

// stat is os.Lstat unless a test gives another.
func (o taskOneOffs) stat(path string) (fs.FileInfo, error) {
	if o.statFn != nil {
		return o.statFn(path)
	}
	return os.Lstat(path)
}

// oneOffName is a fresh name for an agent from profile, as the manager would
// choose.
func oneOffName(profile string) (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return profile + "-" + hex.EncodeToString(b[:]), nil
}

func (o taskOneOffs) Kill(ctx context.Context, owner access.Subject, agent, transcript string) (task.OneOffResult, error) {
	// The harvest goes in the task's log, so no one else is told of it.
	if owner.Kind == access.KindPerson {
		owner = access.Operator
	}
	res, err := o.mgr.Kill(ctx, temp.KillRequest{Name: agent, Requester: owner, NoReport: true, Transcript: transcript})
	if errors.Is(err, temp.ErrNotFound) {
		if _, ok := o.mgr.Registry.TempOf(agent); !ok {
			return task.OneOffResult{Gone: true}, nil
		}
	}
	if err != nil {
		return task.OneOffResult{}, err
	}
	return oneOffResult(res), nil
}

func oneOffResult(res temp.KillResult) task.OneOffResult {
	out := task.OneOffResult{Harvest: res.Harvest.ID, TranscriptErr: res.TranscriptErr}
	switch res.KeptReason() {
	case temp.ReasonIncomplete:
		out.WorkdirReason = "the harvest was incomplete"
	case temp.ReasonRemovalFailed:
		out.WorkdirReason = "removal failed"
	}
	return out
}

// taskLiveness says an assignee has gone quiet when
// its status flag is idle.
type taskLiveness struct {
	reg        *registry.Registry
	thresholds func() registry.Thresholds
}

func (l taskLiveness) Stalled(agent string) (time.Time, bool) {
	now, th := time.Now(), thresholdsOf(l.thresholds)
	for _, v := range l.reg.All() {
		if v.Profile.Name == agent {
			return v.LastActivity, v.Flag(now, th) == registry.FlagIdle
		}
	}
	return time.Time{}, false
}

// taskResponsiveness says whether a task's assignee waits on the operator or
// has stopped answering (ADR-0126 point 5).
type taskResponsiveness struct {
	// asking are the agents with a question waiting on the operator: a gate
	// question or a menu put to them.
	asking func() []string
	reg    *registry.Registry
	after  time.Duration
	now    func() time.Time
}

func (r taskResponsiveness) Asking(agent string) bool {
	return slices.Contains(r.asking(), agent)
}

// askingAgents are the agents a gate question or a menu question of waits
// on the operator.
func askingAgents(gates *gate.Pending, menus *prompt.Pending) func() []string {
	return func() []string {
		var out []string
		for _, w := range gates.List() {
			out = append(out, w.Agent)
		}
		for _, w := range menus.List() {
			out = append(out, w.Agent)
		}
		return out
	}
}

func (r taskResponsiveness) Unresponsive(agent string, progress time.Time) (time.Duration, bool) {
	if r.Asking(agent) || r.reg.Calling(agent) || !r.reg.ActivityKnown(agent) {
		return 0, false
	}
	last, ok := r.reg.LastActive(agent)
	if !ok || last.IsZero() {
		return 0, false
	}
	if progress.After(last) {
		last = progress
	}
	silent := r.now().Sub(last)
	return silent, silent >= r.after
}

type taskNotifier interface {
	operatorNotifier
	NotifyPerson(context.Context, string, core.Message) (core.Message, error)
}

// Resolve legacy agent owners until the store rewrite in ADR-0155 point 11.
func notifyOwner(userOf func(string) string, nodeOwner string, to taskNotifier, notice func() string) func(context.Context, string, core.Notice, string) {
	return func(ctx context.Context, owner string, n core.Notice, body string) {
		s, err := access.ParseSubject(owner)
		if err != nil {
			slog.Warn("invalid task owner", "owner", owner)
			return
		}
		if s.Kind == access.KindAgent {
			user := userOf(s.Name)
			s = access.Operator
			if user != "" && user != nodeOwner {
				s = access.Person(user)
			}
		}
		n.Owner = s.String()
		text := notice() + " " + body
		if s.Kind == access.KindPerson {
			_, err = to.NotifyPerson(ctx, s.Name, core.Message{Sender: core.Pao, Text: text, Notice: &n})
		} else {
			err = tellOperators(ctx, to, &n, text)
		}
		if err != nil {
			slog.Warn("could not deliver a task notice", "owner", owner, "error", err)
		}
	}
}

// Running reports whether agent is running here.
func (f taskFleet) Running(agent string) bool {
	_, state, ok := f.reg.Lookup(agent)
	return ok && state == core.Running
}

// Tell tells a running agent; one that is not running has no work to stop, and
// telling it would only start it.
func (f taskFleet) Tell(ctx context.Context, agent, owner, text string) error {
	if !f.Running(agent) {
		return nil
	}
	return f.Deliver(ctx, agent, owner, text)
}

// taskTools says which tool names are pao's proxied tools, and whether an
// agent's own access reaches one.
type taskTools struct {
	auth  access.Authorizer
	tools map[string][]string
}

func newTaskTools(auth access.Authorizer, ups []config.MCPUpstream) taskTools {
	t := taskTools{auth: auth, tools: map[string][]string{}}
	for _, u := range upstream.Offered(ups) {
		t.tools[u.Name] = u.Tags
	}
	return t
}

func (t taskTools) Proxied(tool string) bool { _, ok := t.tools[tool]; return ok }

func (t taskTools) Carried(tags []string, tool string) bool {
	for _, tag := range tags {
		if slices.Contains(t.tools[tool], tag) {
			return true
		}
	}
	return false
}

func (t taskTools) Reaches(agent, tool string) bool {
	tags, ok := t.tools[tool]
	return ok && access.Allowed(t.auth, access.Agent(agent), access.CallTool, access.ToolResource(tool, tags))
}

// upstreamCredential is how pao reads an upstream server's credential: its
// bound secret, read afresh each time it is asked, or the token its
// credential_env held at start; nil for a server that needs none.
func upstreamCredential(u config.MCPUpstream, o config.Orchestrator, fromEnv map[string]string) func() (string, error) {
	switch {
	case u.Secret != "":
		read := egress.ReadSecret(o, fromEnv)
		return func() (string, error) {
			b, err := read(u.Secret)
			return string(b), err
		}
	case u.CredentialEnv != "":
		token := os.Getenv(u.CredentialEnv)
		return func() (string, error) { return token, nil }
	}
	return nil
}

// upstreamServer is the upstream server u, presenting its credential.
func upstreamServer(u config.MCPUpstream, o config.Orchestrator, fromEnv map[string]string) *upstream.Server {
	srv := upstream.New(u, upstreamCredential(u, o, fromEnv))
	if u.OAuth != nil {
		srv.WithOAuth(upstreamOAuth(*u.OAuth, o, fromEnv))
	}
	return srv
}

// formConfirmer puts an upstream server's confirmation form to the operator
// as a gate question about the call it confirms, with the server's message
// attached as its words (ADR-0103 points 3 and 8).
type formConfirmer struct{ gate *gate.Gate }

func (c formConfirmer) Confirm(ctx context.Context, f upstream.Form) bool {
	return c.gate.Confirm(ctx, gate.Request{
		Agent:    f.Agent,
		Tool:     mcpsrv.ProxiedAction(f.Tool),
		Input:    f.Args,
		Note:     fmt.Sprintf("upstream %q asks the operator to confirm this call", f.Server),
		Attached: f.Message,
	}).Allow
}

// upstreamOAuth reads and writes the secrets of an upstream's OAuth
// credential (ADR-0102 points 1 and 3). The refresh token is a secret held in
// a file, which configuration checking ensures.
func upstreamOAuth(oa config.UpstreamOAuth, o config.Orchestrator, fromEnv map[string]string) upstream.OAuthSecrets {
	read := egress.ReadSecret(o, fromEnv)
	reader := func(name string) func() (string, error) {
		return func() (string, error) {
			b, err := read(name)
			return string(b), err
		}
	}
	return upstream.OAuthSecrets{
		ClientSecret: reader(oa.ClientSecret),
		RefreshToken: reader(oa.RefreshToken),
		SaveRefreshToken: func(v string) error {
			s, ok := o.Secret(oa.RefreshToken)
			if !ok || s.File == "" {
				return fmt.Errorf("secret %q is not held in a file", oa.RefreshToken)
			}
			return upstream.SaveSecretFile(s.File, v)
		},
	}
}

// taskHasSecret says whether a task may name a secret: one that is configured
// and is not a server's, a provider's or an exec host's credential, which to
// a task is not configured (ADR-0053 point 1, ADR-0057 point 3, ADR-0064 point
// 4).
func taskHasSecret(o orchestrator) func(name string) bool {
	return func(name string) bool {
		return o().ForAgents(name)
	}
}

// taskSecretTags are the tags a task must carry one of to name a secret
// (ADR-0044 point 2); none for a secret that sets none.
func taskSecretTags(o orchestrator) func(name string) []string {
	return func(name string) []string {
		s, _ := o().Secret(name)
		return s.Tags
	}
}

// taskPriorities gives the node's task priorities in effect, as the task
// service keeps them (ADR-0113).
func taskPriorities(o orchestrator) func() task.Priorities {
	return func() task.Priorities {
		p := o().Priorities
		return task.Priorities{Order: p.Order(), Exempt: p.Exempt(), Default: p.Default}
	}
}
