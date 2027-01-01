// Package nodeadmin is the substrate every tool that manages the node itself is
// built on (ADR-0137): it says which agents may ask, decides by what a change
// does which of the two tags it needs, puts each act to the gate at its danger
// level with the whole of the change, writes the configuration only once the
// act is allowed and only through the store that refuses before it writes, and
// records who made each change and how it was let through.
//
// An agent carrying a node-admin tag may ask to change the node's
// configuration and to restart and update it; one carrying a node-root tag may
// ask for all of that and to change the node's keys too. The capability is the
// right to ask: every act goes to the gate.
package nodeadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/configsync"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
)

var (
	// ErrForbidden is an act the asking agent's tags do not reach.
	ErrForbidden = errors.New("forbidden")
	// ErrDenied is an act the gate refused, or left unanswered.
	ErrDenied = errors.New("request denied")
	// ErrInvalid is a change refused before the gate: one that does not load,
	// or that is not an agent's to make.
	ErrInvalid = errors.New("invalid change")
	// ErrGitSourced is a configuration change on a git-sourced folder that
	// could not be committed for the agent once written (ADR-0140):
	// the folder is pinned by a rollback, or the files it writes already hold
	// uncommitted changes. It is refused before the gate and before anything
	// is written.
	ErrGitSourced = errors.New("the configuration folder is git-sourced and cannot take the change as a commit")
)

// Git commits an agent's write on a git-sourced folder and pushes it
// (ADR-0140). configsync.Writes is the one pao uses.
type Git interface {
	// Lock holds off anything else pao runs in the working trees files lie
	// in (a `pao config sync` from the command line) until it is released.
	Lock(ctx context.Context, files []string) (func(), error)
	// Ready refuses, before they are written, a change to files that could
	// not be committed, or one made while a working tree guard lies in is
	// pinned, and returns those of files to commit once written.
	Ready(ctx context.Context, files, guard []string) ([]string, error)
	// Commit commits files, already written, and pushes them.
	Commit(ctx context.Context, files []string, message string) ([]configsync.Committed, error)
}

// gitTimeout bounds the commit and push after a write, which run even when
// the asking is gone: the write is done by then.
const gitTimeout = 2 * time.Minute

// Gate is the approval gate, as an agent's asking goes to it.
type Gate interface {
	Decide(ctx context.Context, req gate.Request) gate.Decision
}

// Service carries an agent's asking to manage the node.
type Service struct {
	Operator   func(context.Context, access.Subject, OperatorInput) (any, error)
	Operations string
	LogDir     string
	// Store is the one writer of the configuration folder (ADR-0133 point 4).
	Store *config.Store
	// Carries says which tags an agent carries now, read afresh at each act.
	Carries func(agent string) []string
	// TierOf is the tier tags give, read from the configuration in effect so
	// a reload is seen. Nil gives none, so nothing is allowed.
	TierOf func(tags []string) config.NodeTier
	// Gate judges every act. Nil refuses every act.
	Gate Gate
	// Warn tells the operator of an act no operator answered for (ADR-0137
	// point 7). Nil tells no one; the log still records it.
	Warn func(ctx context.Context, kind, text string)
	// Log records each act, who made it and how it was let through. Nil is
	// slog.Default.
	Log *slog.Logger
	// RestartNode asks the node to stop and start again, its agents kept
	// running (ADR-0051). Nil means the node cannot be restarted from inside.
	RestartNode func()
	// RestartCheck, when set, must pass before a restart: the configuration on
	// disk would start the node again.
	RestartCheck func() error
	// Restarts guards against agents restarting the node in a loop, an update
	// counted as the restart it makes. Nil refuses every restart and update.
	Restarts *RestartGuard
	// UpstreamHistory remembers where a removed MCP server's name pointed, so
	// a create under it shows the gate the move (ADR-0138 point 4). Nil
	// remembers nothing: such a create shows the earlier URL as not known.
	UpstreamHistory UpstreamHistory
	// UpdateNode asks the node to stop, install the release u names and start
	// again, its agents kept running. It keeps u durably before it returns, so
	// the node that comes back reports the outcome with ReportUpdate; an error
	// leaves the node as it is. Nil means the node cannot be updated from
	// inside.
	UpdateNode func(u PendingUpdate) error
	// Version is the release the node runs, shown at the gate beside the one
	// an update is to.
	Version string
	// LatestRelease names the newest published release. Nil refuses an update
	// to "latest".
	LatestRelease func(ctx context.Context) (string, error)
	// Git commits a write on a git-sourced folder and pushes it. Nil is
	// configsync.Writes with git on the path.
	Git Git
	// Probe sends a test request carrying a secret's value through the
	// egress proxy, for a secret check (ADR-0137 point 6). Nil makes no test
	// request.
	Probe Probe
	// SecretEnv is the value of the secret name held in the variable env, as
	// the node read it at start, and whether it read that variable for that
	// secret then. Nil has read none.
	SecretEnv func(name, env string) (string, bool)
	// Running is the secret entry name as the running node took it at start,
	// the one the egress proxy fills in, and whether it took one by that
	// name. A check sends no test request while the saved entry differs from
	// it. Nil has taken none.
	Running func(name string) (config.Secret, bool)

	// gitMu keeps one agent's write and its commit together, so two writes
	// never share or race a commit.
	gitMu sync.Mutex
}

// Outcome says what an allowed act did.
type Outcome struct {
	// Tier is the tier the act needed.
	Tier config.NodeTier
	// Action is the name the gate judged it by.
	Action string
	// Decision is the gate's.
	Decision gate.Decision
	// Answered says the operator answered the question, and so read it all.
	Answered bool
	// Read says the act only read the node and changed nothing. It is logged
	// like any act, but the operator is not told of it: the notice of an act
	// no operator answered for is for a change (ADR-0137 point 7).
	Read bool
	// Result is what the configuration write did; empty for an act that is
	// not one. On a git-sourced folder its Note also says what was committed
	// and pushed.
	Result config.Result
	// Commits are the commits a write on a git-sourced folder made, one per
	// working tree, each with whether it was pushed.
	Commits []configsync.Committed
	// CommitErr is why a write on a git-sourced folder was written but not
	// committed. The write stands; the operator is told.
	CommitErr error
	// Unchanged says the change was already so: nothing was asked or written.
	Unchanged bool
	// Detail is what the gate was shown for an act that is not a
	// configuration write: its kind, its tier and the caller's details, such
	// as the version an update is to. For a configuration write it is what
	// the gate was shown beyond the change itself, such as where a proxied
	// server's name pointed before and what follows it (ADR-0138 point 4).
	Detail map[string]any
}

// kindPattern is what an act's kind is named: its own action at the gate.
var kindPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Action is the name the gate judges an act of kind at tier by: under
// "pao.node_root." for NodeRoot, under "pao.node_admin." otherwise, which the
// shipped danger groups place at their levels (ADR-0137 point 3).
func Action(tier config.NodeTier, kind string) string {
	if tier == config.NodeRoot {
		return strings.TrimSuffix(gate.NodeRootActions, "*") + kind
	}
	return strings.TrimSuffix(gate.NodeAdminActions, "*") + kind
}

// Tier is the tier who's tags give it now: NodeNone for anyone but an agent.
func (s *Service) Tier(who access.Subject) config.NodeTier {
	if who.Kind != access.KindAgent || s.Carries == nil || s.TierOf == nil {
		return config.NodeNone
	}
	return s.TierOf(s.Carries(who.Name))
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Write makes change c, of kind kind, to the configuration at the asking of
// who. The change is applied to a candidate and checked whole first, so a bad
// change is refused before anything else (ADR-0137 point 8). On a git-sourced
// folder it is committed and pushed once written (ADR-0140), and refused before
// the gate when it could not be committed. It is refused when it would set a
// person's attachment value (point 6). The tier it needs is decided by what it does, compared
// before and after (point 1), and who's tags must reach it. The gate is asked
// with the whole change, each part beside what it replaces (point 2), under
// the action of that tier and kind (point 3). Only once allowed is it written,
// and only if the configuration is still the one judged. The log records who
// made it and how it was let through, and the operator is told of a change no
// operator answered for (point 7).
func (s *Service) Write(ctx context.Context, who access.Subject, kind string, c config.Change) (Outcome, error) {
	return s.write(ctx, who, kind, c, nil)
}

// judge checks a proposal further before it goes to the gate, and returns
// what more the gate is to be shown of it. An error refuses the change whole.
type judge func(p *config.Proposal) (map[string]any, error)

// write is Write with more to check, and more to show the gate, once the
// change is proposed and before it is put to the gate.
func (s *Service) write(ctx context.Context, who access.Subject, kind string, c config.Change, more judge) (Outcome, error) {
	if err := s.mayAsk(who, kind); err != nil {
		return Outcome{}, err
	}
	if s.Store == nil {
		return Outcome{}, fmt.Errorf("%w: no configuration store", ErrForbidden)
	}
	p, err := s.Store.Propose(c)
	if err != nil {
		return Outcome{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if p == nil {
		return Outcome{Unchanged: true}, nil
	}
	if _, err := s.gitReady(ctx, p); err != nil {
		return Outcome{}, err
	}
	for _, k := range p.PaoKeys() {
		if !slices.Contains(config.RewrittenKeys, k) {
			return Outcome{}, fmt.Errorf("%w: pao.yaml %s: is the operator's alone", ErrInvalid, k)
		}
	}
	if person, sys, ok := config.SetAttachmentValue(p.Before, p.After); ok {
		return Outcome{}, fmt.Errorf("%w: the value of %s's attachment for %s is set by the operator, not by an agent; an agent may add the entry empty or remove it", ErrInvalid, person, sys)
	}
	need, why := p.Tier()
	if err := s.reaches(who, need, why); err != nil {
		return Outcome{}, err
	}
	act := Action(need, kind)
	detail := map[string]any{"kind": kind, "tier": need.String(), "changes": p.Changes}
	if len(why) > 0 {
		detail["why"] = why
	}
	var extra map[string]any
	if more != nil {
		if extra, err = more(p); err != nil {
			return Outcome{}, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		for k, v := range extra {
			if _, ok := detail[k]; !ok {
				detail[k] = v
			}
		}
	}
	d, err := s.decide(ctx, who, act, detail)
	if err != nil {
		return Outcome{}, err
	}
	// Tags are read afresh after the gate: a tag taken away while the
	// operator was asked takes the act with it.
	if err := s.reaches(who, need, why); err != nil {
		return Outcome{}, err
	}
	out := Outcome{Tier: need, Action: act, Decision: d, Answered: answered(d), Detail: extra}
	out, err = s.ApplyApproved(ctx, who, out, p)
	if err != nil {
		return Outcome{}, err
	}
	s.record(ctx, who, out, p.Changes)
	return out, nil
}

func (s *Service) git() Git {
	if s.Git != nil {
		return s.Git
	}
	return configsync.Writes{}
}

// gitReady refuses, on a git-sourced folder, a change that could not be
// committed once written, and returns the files to commit. Elsewhere it
// passes with none.
func (s *Service) gitReady(ctx context.Context, p *config.Proposal) ([]string, error) {
	if !p.GitSourced() {
		return nil, nil
	}
	files, err := s.git().Ready(ctx, p.Files(), p.Guarded())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrGitSourced, err)
	}
	return files, nil
}

// commit commits and pushes an allowed write on a git-sourced folder, and says
// what it did in out's note. A failed push leaves the commit, which the next
// sync pushes; a failed commit leaves the write in place, uncommitted, and
// the operator is told, since it blocks the next sync until it is committed or
// discarded.
func (s *Service) commit(ctx context.Context, who access.Subject, out *Outcome, files []string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gitTimeout)
	defer cancel()
	msg := fmt.Sprintf("pao: %s, asked for by %s\n\nWritten through the node tools (ADR-0137), %s.", out.Action, who.String(), howAllowed(out.Decision, out.Answered))
	out.Commits, out.CommitErr = s.git().Commit(ctx, files, msg)
	var notes []string
	for _, c := range out.Commits {
		switch {
		case c.Pushed:
			notes = append(notes, fmt.Sprintf("committed as %s and pushed to %s/%s", short(c.Commit), c.Remote, c.Upstream))
		case c.Remote == "":
			notes = append(notes, fmt.Sprintf("committed as %s on %s; the folder has no remote to push to", short(c.Commit), c.Branch))
		default:
			next := "'pao config sync' pushes it"
			if rejectedAsBehind(c.PushErr) {
				// Sync replays the commit on the remote's new ones.
				next = "the remote has moved ahead; 'pao config sync' replays it on the remote's commits and pushes it"
			}
			notes = append(notes, fmt.Sprintf("committed as %s on %s but not pushed (%v); %s", short(c.Commit), c.Branch, c.PushErr, next))
			s.log().Warn("node change not pushed", "maker", who.String(), "action", out.Action, "commit", c.Commit, "err", c.PushErr)
		}
	}
	if out.CommitErr != nil {
		notes = append(notes, fmt.Sprintf("written but not committed (%v); commit or discard it before the next 'pao config sync'", out.CommitErr))
		s.log().Warn("node change not committed", "maker", who.String(), "action", out.Action, "err", out.CommitErr)
		if s.Warn != nil {
			s.Warn(ctx, core.NoticeNodeChangeFailed, fmt.Sprintf("%s, asked for by %s, was written to the git-sourced configuration folder but not committed: %v. Commit or discard it, or the next 'pao config sync' is refused.", out.Action, who.String(), out.CommitErr))
		}
	}
	if len(notes) == 0 {
		return
	}
	note := strings.Join(notes, "; ")
	if out.Result.Note != "" {
		note = out.Result.Note + "; " + note
	}
	out.Result.Note = note
}

func short(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

// Act asks the gate for an act on the node that is not a configuration write,
// such as a restart or an update (ADR-0137 point 4), of kind kind, shown with
// detail. It needs a node-admin tag. An allowed act is recorded as authorized,
// with the details approved, not as done: the caller does it only when this
// returns no error, and then reports what actually happened with Finish.
func (s *Service) Act(ctx context.Context, who access.Subject, kind string, detail map[string]any) (Outcome, error) {
	return s.act(ctx, who, kind, detail, false)
}

// act is Act, for a read when read is set.
func (s *Service) act(ctx context.Context, who access.Subject, kind string, detail map[string]any, read bool) (Outcome, error) {
	return s.ActAt(ctx, who, kind, detail, read, config.NodeAdmin)
}

// ActAt gates an operation whose required tier depends on its target.
func (s *Service) ActAt(ctx context.Context, who access.Subject, kind string, detail map[string]any, read bool, tier config.NodeTier) (Outcome, error) {
	if err := s.reaches(who, tier, nil); err != nil {
		return Outcome{}, err
	}
	if err := s.mayAsk(who, kind); err != nil {
		return Outcome{}, err
	}
	act := Action(tier, kind)
	shown := map[string]any{"kind": kind, "tier": tier.String()}
	for k, v := range detail {
		if _, ok := shown[k]; !ok {
			shown[k] = v
		}
	}
	d, err := s.decide(ctx, who, act, shown)
	if err != nil {
		return Outcome{}, err
	}
	if err := s.reaches(who, tier, nil); err != nil {
		return Outcome{}, err
	}
	out := Outcome{Tier: tier, Action: act, Decision: d, Answered: answered(d), Read: read, Detail: shown}
	s.authorized(ctx, who, out)
	return out, nil
}

// Finish records what an act Act allowed actually did once the caller has
// carried it out: done when failure is nil, failed otherwise, with the details
// approved. The operator is told of a failure, and of the completion of an act
// no operator answered for, which they were told was allowed but not yet done;
// of neither for a read.
func (s *Service) Finish(ctx context.Context, who access.Subject, out Outcome, failure error) {
	attrs := []any{"maker", who.String(), "action", out.Action, "tier", out.Tier.String()}
	attrs = append(attrs, detailAttrs(out.Detail)...)
	if failure != nil {
		s.log().Warn("node act failed", append(attrs, "err", failure)...)
	} else {
		s.log().Info("node act done", attrs...)
	}
	if s.Warn == nil || out.Read || (failure == nil && out.Answered) {
		return
	}
	var b strings.Builder
	kind := core.NoticeNodeChange
	if failure != nil {
		kind = core.NoticeNodeChangeFailed
		fmt.Fprintf(&b, "%s, asked for by %s, failed: %v", out.Action, who.String(), failure)
	} else {
		fmt.Fprintf(&b, "%s, asked for by %s, was done.", out.Action, who.String())
	}
	writeDetail(&b, out.Detail)
	s.Warn(ctx, kind, b.String())
}

// authorized logs an act Act allowed, with the details approved, and tells the
// operator of one no operator answered for. The act is not done yet.
func (s *Service) authorized(ctx context.Context, who access.Subject, out Outcome) {
	how := "approved by the operator"
	if !out.Answered {
		how = allowedBy(out.Decision)
	}
	attrs := []any{"maker", who.String(), "action", out.Action, "tier", out.Tier.String(), "via", out.Decision.Via, "how", how}
	attrs = append(attrs, detailAttrs(out.Detail)...)
	s.log().Info("node act authorized", attrs...)
	if out.Answered || out.Read || s.Warn == nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s was authorized on the node for %s, %s, without operator confirmation. It is not done yet; its outcome follows.", out.Action, who.String(), how)
	writeDetail(&b, out.Detail)
	s.Warn(ctx, core.NoticeNodeChange, b.String())
}

// callerKeys are the keys of an act's detail the caller gave, in order, leaving
// out the kind and tier pao sets.
func callerKeys(detail map[string]any) []string {
	keys := make([]string, 0, len(detail))
	for k := range detail {
		if k != "kind" && k != "tier" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

func detailAttrs(detail map[string]any) []any {
	var attrs []any
	for _, k := range callerKeys(detail) {
		attrs = append(attrs, k, detail[k])
	}
	return attrs
}

func writeDetail(b *strings.Builder, detail map[string]any) {
	for _, k := range callerKeys(detail) {
		fmt.Fprintf(b, "\n%s: %v", k, detail[k])
	}
}

// mayAsk refuses an asking that is not an agent's carrying a node tag, or that
// names no kind.
func (s *Service) mayAsk(who access.Subject, kind string) error {
	if who.Kind != access.KindAgent {
		return fmt.Errorf("%w: only an agent asks through the node tools; the operator changes the node directly", ErrForbidden)
	}
	if !kindPattern.MatchString(kind) {
		return fmt.Errorf("%w: act kind %q", ErrInvalid, kind)
	}
	if s.Tier(who) == config.NodeNone {
		return fmt.Errorf("%w: only an agent carrying a node-admin or node-root tag manages the node", ErrForbidden)
	}
	return nil
}

// reaches refuses an act who's tags do not reach now.
func (s *Service) reaches(who access.Subject, need config.NodeTier, why []string) error {
	if s.Tier(who) >= need {
		return nil
	}
	msg := fmt.Sprintf("the change needs a %s tag", need)
	if len(why) > 0 {
		msg += " (" + strings.Join(why, "; ") + ")"
	}
	return fmt.Errorf("%w: %s", ErrForbidden, msg)
}

// decide puts an act to the gate. An unanswered question is a refusal.
func (s *Service) decide(ctx context.Context, who access.Subject, act string, detail map[string]any) (gate.Decision, error) {
	if s.Gate == nil {
		return gate.Decision{}, fmt.Errorf("%w: no approval gate is configured", ErrDenied)
	}
	input, err := json.Marshal(detail)
	if err != nil {
		return gate.Decision{}, fmt.Errorf("%w: %v", ErrDenied, err)
	}
	d := s.Gate.Decide(ctx, gate.Request{Agent: who.Name, Tool: act, Input: input})
	if !d.Allow {
		s.log().Info("node act refused", "maker", who.String(), "action", act, "via", d.Via, "reason", d.Reason)
		return d, fmt.Errorf("%w: %s", ErrDenied, d.Reason)
	}
	return d, nil
}

// answered reports whether the operator answered the gate's question, and so
// read the whole act. An act a rule, a remembered allow, a mode or a judge let
// through was seen by no one.
func answered(d gate.Decision) bool { return d.Allow && d.Via == "operator" }

// record logs an allowed configuration write, which is done once written: who made it, what it was, each part with the
// value it replaced, and whether the operator answered or something else let
// it through. The operator is told of one no operator answered for.
func (s *Service) record(ctx context.Context, who access.Subject, out Outcome, changes []config.Changed) {
	how := howAllowed(out.Decision, out.Answered)
	attrs := []any{"maker", who.String(), "action", out.Action, "tier", out.Tier.String(), "via", out.Decision.Via, "how", how}
	if len(changes) > 0 {
		attrs = append(attrs, "changes", changes, "written", out.Result.Written)
		if out.Result.Note != "" {
			attrs = append(attrs, "note", out.Result.Note)
		}
	}
	attrs = append(attrs, detailAttrs(out.Detail)...)
	s.log().Info("node changed", attrs...)
	if out.Answered || s.Warn == nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s was done to the node by %s, %s, without operator confirmation.", out.Action, who.String(), how)
	for _, c := range changes {
		fmt.Fprintf(&b, "\n%s\nwas:\n%s\nnow:\n%s", c.Where, orNone(c.Before), orNone(c.After))
	}
	writeDetail(&b, out.Detail)
	if out.Result.Note != "" {
		fmt.Fprintf(&b, "\n(%s)", out.Result.Note)
	}
	s.Warn(ctx, core.NoticeNodeChange, b.String())
}

// howAllowed says how an act was let through.
func howAllowed(d gate.Decision, answered bool) string {
	if answered {
		return "approved by the operator"
	}
	return allowedBy(d)
}

// allowedBy says what let an act through that no operator answered for.
func allowedBy(d gate.Decision) string {
	via := strings.TrimSpace(d.Via)
	if via == "" {
		via = "the gate"
	}
	if strings.HasPrefix(via, "person:") {
		return fmt.Sprintf("approved by %s (not the operator)", via)
	}
	return fmt.Sprintf("allowed by %s without asking (%s)", via, d.Reason)
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(none)"
	}
	return strings.TrimRight(s, "\n")
}

// KindReadTag gates both listing defined tags and reading a named bundle.
const KindReadTag = "read_tag"

// KindListMounts is a read of the folders tags mount into agents, the changes
// waiting for a restart and the leftovers (ADR-0144); KindCleanMounts removes
// the leftovers.
const (
	KindListMounts  = "list_mounts"
	KindCleanMounts = "clean_mounts"
)

// ReadMounts asks the gate for a read of the node's mounts. It is a read:
// logged, but the operator is not told of it. The caller reads them only when
// this returns no error, and reports with Finish.
func (s *Service) ReadMounts(ctx context.Context, who access.Subject, agent string) (Outcome, error) {
	detail := map[string]any{}
	if agent != "" {
		detail["agent"] = agent
	}
	return s.act(ctx, who, KindListMounts, detail, true)
}

// CleanMounts asks the gate to remove leftovers, the whole of which it is
// shown. The caller removes them only when this returns no error, and reports
// with Finish.
func (s *Service) CleanMounts(ctx context.Context, who access.Subject, leftovers []string) (Outcome, error) {
	if len(leftovers) == 0 {
		return Outcome{}, fmt.Errorf("%w: nothing to clean: every mount belongs to a live agent", ErrInvalid)
	}
	return s.act(ctx, who, KindCleanMounts, map[string]any{"remove": strings.Join(leftovers, "; ")}, false)
}

// ReadTag asks for the read before looking up the name. Only the requested
// scope goes into the gate and audit log. It is a read: logged, but the
// operator is not told of it.
func (s *Service) ReadTag(ctx context.Context, who access.Subject, name string) (config.TagRead, error) {
	if s.Store == nil {
		return config.TagRead{}, errors.New("tag store unavailable")
	}
	detail := map[string]any{"list": name == ""}
	if name != "" {
		if err := config.CheckTagName(name); err != nil {
			return config.TagRead{}, err
		}
		detail["name"] = name
	}
	out, err := s.act(ctx, who, KindReadTag, detail, true)
	if err != nil {
		return config.TagRead{}, err
	}
	result, err := s.Store.ReadTag(name)
	s.Finish(ctx, who, out, err)
	return result, err
}

// rejectedAsBehind reports whether a push failed because the remote branch
// has commits the folder lacks, as git says for a non-fast-forward push.
func rejectedAsBehind(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "non-fast-forward") || strings.Contains(msg, "(fetch first)")
}

// ApplyApproved applies an already gated proposal under the same git lock
// and commit policy as Write.
func (s *Service) ApplyApproved(ctx context.Context, who access.Subject, out Outcome, p *config.Proposal) (Outcome, error) {
	s.gitMu.Lock()
	defer s.gitMu.Unlock()
	if p.GitSourced() {
		// The write and its commit hold the folder's lock, which a sync
		// takes too, so a sync never runs git between them.
		unlock, err := s.git().Lock(ctx, p.Guarded())
		if err != nil {
			return Outcome{}, fmt.Errorf("%w: %v", ErrGitSourced, err)
		}
		defer unlock()
	}
	toCommit, err := s.gitReady(ctx, p)
	if err != nil {
		return Outcome{}, err
	}
	res, err := s.Store.Apply(p)
	if err != nil {
		s.log().Warn("node change not written", "maker", who.String(), "action", out.Action, "err", err)
		return Outcome{}, err
	}
	out.Result = res
	if p.GitSourced() {
		s.commit(ctx, who, &out, toCommit)
	}
	return out, nil
}

const KindReadLog = "read_node_log"

// ReadLog deliberately leaves this action in the yellow node-admin group.
// Don't copy search text into gate history.
func (s *Service) ReadLog(ctx context.Context, who access.Subject, q nodelog.Filter) (nodelog.Result, error) {
	out, err := s.act(ctx, who, KindReadLog, nil, true)
	if err != nil {
		return nodelog.Result{}, err
	}
	result, err := nodelog.Read(s.LogDir, q)
	s.Finish(ctx, who, out, err)
	return result, err
}

// OperatorInput names a single operation. Only the daemon chooses the route.
type OperatorInput struct {
	Operation string            `json:"operation"`
	Name      string            `json:"name,omitempty" jsonschema:"Target name or ID"`
	Query     map[string]string `json:"query,omitempty" jsonschema:"Local API query parameters"`
	Body      map[string]any    `json:"body,omitempty" jsonschema:"Local API JSON object"`
}
