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
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// taskAPI is the task service as the local channel serves it. The channel's
// bearer token identifies the operator, so every call is made as the operator.
type taskAPI struct{ svc *task.Service }

var _ local.TasksAPI = taskAPI{}

func (a taskAPI) Create(ctx context.Context, n local.NewTaskJSON) (local.TaskJSON, error) {
	t, err := a.svc.Create(ctx, access.Operator, task.New{Title: n.Title, Description: n.Description, Done: n.Done, How: n.How, Tags: n.Tags, Parent: n.Parent, Attachments: n.Attachments, StillAsk: n.StillAsk, Priority: n.Priority, Draft: n.Draft})
	if err != nil {
		return local.TaskJSON{}, err
	}
	return local.TaskJSON{Task: t, Folder: task.FolderOpen}, nil
}

func (a taskAPI) List(ctx context.Context) ([]local.TaskJSON, error) {
	es, err := a.svc.List(ctx, access.Operator)
	var out []local.TaskJSON
	for _, e := range es {
		out = append(out, local.TaskJSON{Task: e.Task, Folder: e.Folder})
	}
	return out, err
}

func (a taskAPI) Get(ctx context.Context, id string) (local.TaskJSON, error) {
	e, err := a.svc.Get(ctx, access.Operator, id)
	if err != nil {
		return local.TaskJSON{}, err
	}
	return local.TaskJSON{Task: e.Task, Folder: e.Folder}, nil
}

func (a taskAPI) Cancel(ctx context.Context, id, reason string) (local.TaskJSON, error) {
	t, err := a.svc.Cancel(ctx, access.Operator, id, reason)
	if err != nil {
		return local.TaskJSON{}, err
	}
	return local.TaskJSON{Task: t, Folder: task.FolderArchive}, nil
}

func (a taskAPI) Resume(ctx context.Context, id string) (local.TaskJSON, error) {
	t, err := a.svc.Resume(ctx, access.Operator, id)
	if err != nil {
		return local.TaskJSON{}, err
	}
	return local.TaskJSON{Task: t, Folder: task.FolderOpen}, nil
}

func (a taskAPI) Comment(ctx context.Context, id, text string) (local.TaskJSON, error) {
	return entry(a.svc.Comment(ctx, access.Operator, id, text))
}

func (a taskAPI) Edit(ctx context.Context, id string, e local.EditTaskJSON) (local.TaskJSON, error) {
	return entry(a.svc.EditTask(ctx, access.Operator, id, task.Edit{Title: e.Title, Description: e.Description, Done: e.Done, How: e.How, Tags: e.Tags}))
}

func (a taskAPI) Release(ctx context.Context, id, reason string) (local.TaskJSON, error) {
	return entry(a.svc.Release(ctx, access.Operator, id, reason))
}

func (a taskAPI) Accept(ctx context.Context, id string) (local.TaskJSON, error) {
	return entry(a.svc.Accept(ctx, access.Operator, id))
}

func (a taskAPI) SetPriority(ctx context.Context, id, priority string) (local.TaskJSON, error) {
	return entry(a.svc.SetPriority(ctx, access.Operator, id, priority))
}

func (a taskAPI) Promote(ctx context.Context, id string) (local.TaskJSON, error) {
	return entry(a.svc.Promote(ctx, access.Operator, id))
}

// entry is a task that is not over, as the local channel serves it.
func entry(t task.Task, err error) (local.TaskJSON, error) {
	if err != nil {
		return local.TaskJSON{}, err
	}
	return local.TaskJSON{Task: t, Folder: task.FolderOpen}, nil
}

// taskFleet is the node's agents as dispatch sees them: this node's agents, but
// never the governor, which translates commands and runs no work.
type taskFleet struct {
	reg *registry.Registry
	// turns delivers pao's message about a task, starting the agent's turn
	// for the task's owner (ADR-0088).
	turns    taskTurns
	governor string
}

// taskTurns delivers pao's message about a task of owner's to an agent.
type taskTurns interface {
	DeliverForTask(ctx context.Context, p core.Profile, m core.Message, owner access.Subject) []route.Result
}

func (f taskFleet) Candidates() []task.Candidate {
	var out []task.Candidate
	for _, a := range f.reg.All() {
		p := a.Profile
		if p.Node != "" || (f.governor != "" && p.Name == f.governor) {
			continue
		}
		out = append(out, task.Candidate{Name: p.Name, Tags: p.Tags, Account: p.Account, Budget: p.Budget, Running: a.State == core.Running})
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

// taskOneOffs spawns and kills the temporary agents pao starts for tasks,
// through the temporary-agent manager, with the task's owner as requester: the
// access matrix and the gate judge each as the owner's own spawn or kill.
type taskOneOffs struct {
	mgr *temp.Manager
	// egress puts each one-off behind the egress plane; orch says which
	// secrets are injected; warn tells the operators a one-off runs
	// unconfined.
	egress *egressPlane
	orch   config.Orchestrator
	warn   func(string)
	// quiet is how long a removed transcript must stay gone, and poll how
	// often that is checked; zero is 3s and 100ms.
	quiet, poll time.Duration
	// statFn replaces os.Lstat in the stay-gone loop, for tests.
	statFn func(string) (fs.FileInfo, error)
}

func (o taskOneOffs) Recipes() []task.Recipe {
	set, err := o.mgr.Recipes()
	if err != nil {
		slog.Warn("dispatch: recipes could not be read", "error", err)
		return nil
	}
	for _, f := range set.Failed() {
		slog.Warn("dispatch: a recipe file is left out", "error", f.Err)
	}
	var out []task.Recipe
	for _, n := range set.Names() {
		r, _ := set.Get(n)
		out = append(out, task.Recipe{Name: n, Tags: r.Tags, Account: r.AccountName(), Budget: r.Budget, Checkouts: r.Workdir.Git != nil && r.Workdir.Git.Dir != ""})
	}
	return out
}

func (o taskOneOffs) Spawn(ctx context.Context, owner access.Subject, recipe, secret, checkout string, tags []string) (profile core.Profile, err error) {
	req := temp.SpawnRequest{Recipe: recipe, Requester: owner, Channel: "local", OneOff: true, Tags: tags, Checkout: checkout}
	// The agent's name is chosen first, so its egress and its secret are in
	// place before it starts: its environment is made once, at launch.
	name, err := oneOffName(recipe)
	if err != nil {
		return core.Profile{}, err
	}
	req.Name = name
	if o.egress != nil {
		switch err := o.egress.register(name); {
		case errors.Is(err, errUnconfined):
			if o.warn != nil {
				o.warn(fmt.Sprintf("one-off %s runs unconfined, with the node's open network: %v", name, err))
			}
		case err != nil:
			return core.Profile{}, err
		}
		defer func() {
			if err != nil {
				_ = o.egress.stop(name)
			}
		}()
	}
	// A task's one-off speaks on the local channel, the operator's own, whatever
	// other channels the node has.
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
// it will not remove, a transcript that is not there, or one still there after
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
	for _, f := range slices.Sorted(maps.Keys(locators)) {
		own = append(own, locators[f](home, workdir))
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

// oneOffName is a fresh name for an agent from recipe, as the manager would
// choose.
func oneOffName(recipe string) (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return recipe + "-" + hex.EncodeToString(b[:]), nil
}

func (o taskOneOffs) Kill(ctx context.Context, owner access.Subject, agent string) (string, bool, error) {
	// The harvest goes in the task's log, so no one else is told of it.
	res, err := o.mgr.Kill(ctx, temp.KillRequest{Name: agent, Requester: owner, NoReport: true})
	if errors.Is(err, temp.ErrNotFound) {
		if _, ok := o.mgr.Registry.TempOf(agent); !ok {
			return "", true, nil
		}
	}
	if err != nil {
		return "", false, err
	}
	return res.Harvest.ID, false, nil
}

// taskLiveness says a temporary assignee has gone quiet when its status flag
// is idle. A configured agent carries no such flag yet, so it is never called
// quiet.
type taskLiveness struct {
	reg        *registry.Registry
	thresholds func() registry.Thresholds
}

func (l taskLiveness) Stalled(agent string) bool {
	v, ok := l.reg.TempOf(agent)
	return ok && v.Flag(time.Now(), thresholdsOf(l.thresholds)) == registry.FlagIdle
}

// taskResponsiveness says whether a task's one-off waits on the operator or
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

func (r taskResponsiveness) Unresponsive(agent string) (time.Duration, bool) {
	if r.Asking(agent) || r.reg.Calling(agent) || !r.reg.ActivityKnown(agent) {
		return 0, false
	}
	last, ok := r.reg.LastActive(agent)
	if !ok || last.IsZero() {
		return 0, false
	}
	silent := r.now().Sub(last)
	return silent, silent >= r.after
}

// taskNoticeTo is where a task's notice to its owner can go: into a running
// agent's session, or to the operators.
type taskNoticeTo interface {
	Running(agent string) bool
	Deliver(ctx context.Context, agent, owner, text string) error
}

// notifyOwner delivers a task's notice to its owner (ADR-0061 point 2): into
// the owner agent's own session when it is running, as an input it acts on,
// and otherwise to the operators, as for an operator owner, so a notice is
// never lost to a stopped agent. What cannot be delivered is logged, never
// written to the task, so a failed notice is not itself a change.
func notifyOwner(to taskNoticeTo, operators interface {
	NotifyOperators(ctx context.Context, m core.Message) (core.Message, error)
}, notice func() string) func(ctx context.Context, owner, body string) {
	return func(ctx context.Context, owner, body string) {
		label := notice()
		text := label + " " + body
		if s, err := access.ParseSubject(owner); err == nil && s.Kind == access.KindAgent {
			why := "which is not running"
			if to.Running(s.Name) {
				err := to.Deliver(ctx, s.Name, owner, text)
				if err == nil {
					return
				}
				slog.Warn("could not deliver a task notice to its owner; telling the operators", "owner", owner, "error", err)
				why = "which could not be told"
			}
			text = fmt.Sprintf("%s For %s, %s: %s", label, owner, why, body)
		}
		if _, err := operators.NotifyOperators(ctx, core.Message{Sender: task.Pao, Text: text}); err != nil {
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

// resolveSecret reads a secret's value from where the orchestrator config holds
// it: a variable's value as read at start, before it was taken out of the
// environment, or a file's as it is now. Its errors name the secret and where
// it was looked for, never a value.
func resolveSecret(o config.Orchestrator, fromEnv map[string]string) func(name string) ([]byte, error) {
	read := readSecret(o, fromEnv)
	return func(name string) ([]byte, error) {
		// A server's, a channel's or a host's key is never
		// resolved into a run (ADR-0053 point 1, ADR-0057 point 3, ADR-0064
		// point 4).
		if o.BoundToUpstream(name) || o.BoundToProvider(name) || o.BoundToGrant(name) || o.BoundToSSH(name) || o.BoundToAccount(name) {
			return nil, fmt.Errorf("no secret named %q is configured", name)
		}
		return read(name)
	}
}

// egressSecret resolves a secret the egress proxy puts into a call: any a run
// may be given, and an account's login, which only its own agents' rule names
// and which the proxy alone ever holds (ADR-0111 point 2).
func egressSecret(o config.Orchestrator, fromEnv map[string]string) func(name string) ([]byte, error) {
	run, read := resolveSecret(o, fromEnv), readSecret(o, fromEnv)
	return func(name string) ([]byte, error) {
		if o.BoundToAccount(name) {
			return read(name)
		}
		return run(name)
	}
}

// readSecret reads a configured secret's value, from the daemon's environment
// as it was at start or from its file.
func readSecret(o config.Orchestrator, fromEnv map[string]string) func(name string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		s, ok := o.Secret(name)
		switch {
		case !ok:
			return nil, fmt.Errorf("no secret named %q is configured", name)
		case s.Env != "":
			v := fromEnv[name]
			if v == "" {
				return nil, fmt.Errorf("secret %q: variable %s is empty", name, s.Env)
			}
			return []byte(v), nil
		default:
			b, err := os.ReadFile(s.File)
			if err != nil {
				return nil, fmt.Errorf("secret %q: %w", name, err)
			}
			return b, nil
		}
	}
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
		read := readSecret(o, fromEnv)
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
	read := readSecret(o, fromEnv)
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
