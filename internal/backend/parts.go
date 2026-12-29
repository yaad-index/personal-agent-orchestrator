package backend

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// The parts below are the rest of what a backend brings besides starting an
// agent. An adapter has the ones its backend needs, and the rest of pao reaches
// each of them through the table, never through the adapter's own package
// (ADR-0077): only the adapter's package and the table of adapters name a
// backend.

// Transcripter is an adapter whose backend writes a transcript pao reads.
type Transcripter interface {
	// TranscriptFormat is the name a profile's transcript.format gives it.
	TranscriptFormat() string
	// TranscriptReader turns a line of it into entries.
	TranscriptReader() core.TranscriptReader
	// TranscriptDir is where the backend writes the transcripts of agent p's
	// sessions, started in its workdir, for the node user whose home is home.
	TranscriptDir(home string, p core.Profile) string
}

// SharedTranscripter is a Transcripter whose backend once wrote every agent's
// transcripts in the node user's own home, where it no longer writes them for
// an agent: a profile's stored transcript path there is stale, and the agent's
// own path is derived in its place.
type SharedTranscripter interface {
	// SharedTranscript reports whether path is inside that shared place in
	// the home of the node user whose home is home.
	SharedTranscript(home, path string) bool
}

// InputGlypher is an adapter whose backend draws its idle input line starting
// at a glyph of its own, the shape by which an agent is read as ready for
// input whatever the text around it says.
type InputGlypher interface {
	// InputGlyphs are the glyphs that start the backend's idle input line.
	InputGlyphs() []string
}

// InputGlyphs returns the glyphs that start the idle input line of p's
// backend, none when its adapter declares none.
func (t Table) InputGlyphs(p core.Profile) []string {
	if g, ok := t[p.Backend].(InputGlypher); ok {
		return g.InputGlyphs()
	}
	return nil
}

// ContextReporter is an adapter whose backend's context usage can be read
// from its transcript (ADR-0069 point 1).
type ContextReporter interface {
	ContextReader() core.ContextReader
}

// HookCall is a call in the gate's vocabulary. ParseHook translates native
// tool names and arguments before rules, grants and stored decisions see
// them. Only equivalent operations may share a policy name (ADR-0063).
type HookCall struct {
	Tool  string
	Input json.RawMessage
}

// Hooker is an adapter whose backend runs pao's gate hook before each tool
// call, in the backend's own wire format. The backend runs the hook in the
// agent's environment, where the hook finds the agent's token in
// EnvAgentToken: the gate asks for the agent the token belongs to. Neither
// the hook's command nor its input names the agent.
type Hooker interface {
	// ParseHook reads the call the backend gave the hook on standard input.
	ParseHook(r io.Reader) (HookCall, error)
	// HookReply is what the hook prints to tell the backend to let the call
	// run or to block it, with the reason the agent is shown.
	HookReply(allow bool, reason string) []byte
}

// WorkspaceReports delivers only native, timestamped observations.
// A terminal limit does not necessarily include a new figure.
type WorkspaceReports struct {
	Figure      func(core.BudgetFigure, time.Time)
	Unsupported func(time.Time)
	Limited     func(time.Time)
}

// Meter gives a metered account's figure (ADR-0035) for an account whose
// reader names it: read by a reader, or reported by the account's agents.
type Meter struct {
	// Credentials says the reader reads the account's credential from a file,
	// which the account must then name.
	Credentials bool
	// Reported says the figure is reported by the account's own agents, from
	// their status line or live transcript (ADR-0110). New is nil.
	Reported bool
	// WeeklyOnly indicates a plan with no five-hour limit.
	WeeklyOnly bool
	// Transcript builds a live reader for a workspace that reports native limits.
	Transcript func(WorkspaceReports) core.TranscriptReader
	// New returns the reader for an account, given its credentials path.
	New func(credentials string) core.AccountReader
	// Login, when set, is how the account's agents can be given a long-lived
	// login token at pao's egress proxy, never holding it themselves
	// (ADR-0111).
	Login *Login
}

// Login is how an account's long-lived login token is put into its agents'
// calls: filled at the proxy for Host, the agent holding a placeholder in Env.
type Login struct {
	Host string
	Env  string
	// Lasts is how long a token lasts from when it was issued.
	Lasts time.Duration
	// RenewCommand is the operator command for obtaining a new token.
	// pao displays it in notices and never executes it.
	RenewCommand string
}

// LoginKeeper is an adapter whose backend can be given its login at pao's
// proxy (ADR-0111). Such an agent must hold no other credential.
type LoginKeeper interface {
	// CheckLogin reports what in the agent's view would be a credential
	// besides the injected token, or would turn the agent to another one: an
	// interactive login's file, a saved API key, a key helper. home is the
	// node user's home, workdir the agent's.
	CheckLogin(home, workdir string) error
	// LoginScrub names the environment variables that would outrank the
	// injected token or send the agent's calls elsewhere: each is unset in
	// the agent's launch.
	LoginScrub() []string
}

// StatusLiner is an adapter whose backend runs a status-line command pao
// installs, and gives it the account's limits (ADR-0110 point 2).
type StatusLiner interface {
	// ParseStatusLine reads what the backend gave the command on standard
	// input.
	ParseStatusLine(r io.Reader) (core.BudgetReport, error)
}

// Meterer is an adapter whose backend's login has a budget pao can read, by
// the name an account's reader gives.
type Meterer interface {
	Meters() map[string]Meter
}

// Keeper is an adapter whose backend keeps files of its own inside an agent's
// working directory, which are never read out to a person (ADR-0052).
type Keeper interface {
	// KeptDirs are the names of those directories.
	KeptDirs() []string
}

// Homer is an adapter whose backend keeps its own files in the node user's
// home directory, which an agent confined with none of that home must still
// see to run (ADR-0097 point 1).
type Homer interface {
	// HomeBinds are the paths in home the backend writes, and those it must
	// only read: any setting there that could turn the gate hook off among
	// them (point 2).
	HomeBinds(home string) (rw, ro []string)
}

// SessionHomer limits a confined agent to its own backend state.
type SessionHomer interface {
	SessionBinds(p core.Profile, home string) (rw, ro []string)
}

// HarnessHomer is an adapter that gives each agent its backend's own home, its
// history, settings and caches its alone, in place of the node user's
// (ADR-0130 point 2).
type HarnessHomer interface {
	// HarnessHome makes p's own home ready under home, the node user's, and
	// says where it is.
	HarnessHome(p core.Profile, home string) (HarnessHome, error)
}

// HarnessHome is an agent's own home for its backend.
type HarnessHome struct {
	// Dir is the home, written by the agent alone.
	Dir string
	// Env tells the backend to keep its state in Dir.
	Env []string
	// Shown are the node user's own files the agent reads in Dir, read-only,
	// as its profile inherits them. Each is there on the host.
	Shown []Shown
	// Managed are every path in Dir the user's files may be shown at, shown
	// now or not: what pao left at one is cleared before each start.
	Managed []string
}

// Shown puts the node user's file or directory From at At, in an agent's own
// home.
type Shown struct {
	From, At string
}

// HarnessHome is p's own home for its backend, ok false where its adapter
// gives none.
func (t Table) HarnessHome(p core.Profile, home string) (HarnessHome, bool, error) {
	h, ok := t[p.Backend].(HarnessHomer)
	if !ok {
		return HarnessHome{}, false, nil
	}
	hh, err := h.HarnessHome(p, home)
	return hh, true, err
}

// ProfileNoter is an adapter with something to tell the operator about an
// agent the configuration loads but its backend cannot run as it is.
type ProfileNoter interface {
	ProfileNote(p core.Profile) string
}

// ProfileNote is what p's adapter has to tell the operator about it, empty
// for nothing.
func (t Table) ProfileNote(p core.Profile) string {
	if n, ok := t[p.Backend].(ProfileNoter); ok {
		return n.ProfileNote(p)
	}
	return ""
}

// HomeBinds returns what p's backend needs of home, nothing where its adapter
// keeps nothing there.
func (t Table) HomeBinds(p core.Profile, home string) (rw, ro []string) {
	if h, ok := t[p.Backend].(SessionHomer); ok {
		return h.SessionBinds(p, home)
	}
	if h, ok := t[p.Backend].(Homer); ok {
		return h.HomeBinds(home)
	}
	return nil, nil
}

// Hider is an adapter whose backend loads part of a category from folders in
// the node user's home, which it shuts out of a confined agent by hiding them
// in the agent's namespace (ADR-0117 point 2).
type Hider interface {
	// HomeHides are the folders in home hidden from a confined agent of p:
	// those holding what p does not inherit.
	HomeHides(p core.Profile, home string) []string
	// NeedsConfinement are the categories p does not inherit that only that
	// hiding shuts out, so that an agent of p cannot be started unconfined
	// (point 3), and what else of p would let it be: empty for nothing else.
	NeedsConfinement(p core.Profile) (cs []Category, or string)
}

// HomeHides returns the folders in home hidden from a confined agent of p,
// none where its adapter hides nothing.
func (t Table) HomeHides(p core.Profile, home string) []string {
	if h, ok := t[p.Backend].(Hider); ok {
		return h.HomeHides(p, home)
	}
	return nil
}

// CheckUnconfined refuses p for an agent that runs unconfined when its
// backend's adapter shuts a category p does not inherit out only in a
// confined agent's namespace (ADR-0117 point 3, as ADR-0025 point 4). It
// names the category.
func (t Table) CheckUnconfined(p core.Profile) error {
	h, ok := t[p.Backend].(Hider)
	if !ok {
		return nil
	}
	cs, or := h.NeedsConfinement(p)
	if len(cs) == 0 {
		return nil
	}
	fix := "confine the agent, or add " + pronoun(len(cs)) + " to inherit"
	if or != "" {
		fix = "confine the agent, add " + pronoun(len(cs)) + " to inherit, or " + or
	}
	return fmt.Errorf("the %q backend adapter cannot shut out %s, which the profile does not inherit, from an agent that runs unconfined: %s", p.Backend, names(cs), fix)
}

// TranscriptReaders returns each adapter's transcript reader by its format.
func (t Table) TranscriptReaders() map[string]core.TranscriptReader {
	out := map[string]core.TranscriptReader{}
	for _, a := range t {
		if tr, ok := a.(Transcripter); ok {
			out[tr.TranscriptFormat()] = tr.TranscriptReader()
		}
	}
	return out
}

// TranscriptDirs returns, by transcript format, where each adapter's backend
// writes the transcripts of an agent's sessions.
func (t Table) TranscriptDirs() map[string]func(home string, p core.Profile) string {
	out := map[string]func(home string, p core.Profile) string{}
	for _, a := range t {
		if tr, ok := a.(Transcripter); ok {
			out[tr.TranscriptFormat()] = tr.TranscriptDir
		}
	}
	return out
}

// ContextReaders returns each adapter's context reader by the transcript
// format it reads, the name a template's compact.reader gives.
func (t Table) ContextReaders() map[string]core.ContextReader {
	out := map[string]core.ContextReader{}
	for _, a := range t {
		if cr, ok := a.(ContextReporter); ok {
			r := cr.ContextReader()
			out[r.Format()] = r
		}
	}
	return out
}

// StatusLiner returns the status-line format of the named backend.
func (t Table) StatusLiner(name string) (StatusLiner, bool) {
	s, ok := t[name].(StatusLiner)
	return s, ok
}

// Hooker returns the hook format of the named backend. An empty name is the
// build's one backend with a hook, for a hook installed before the hook
// command named its backend; with more than one there is none.
func (t Table) Hooker(name string) (Hooker, bool) {
	if name != "" {
		h, ok := t[name].(Hooker)
		return h, ok
	}
	var found []Hooker
	for _, a := range t {
		if h, ok := a.(Hooker); ok {
			found = append(found, h)
		}
	}
	if len(found) != 1 {
		return nil, false
	}
	return found[0], true
}

// Meters returns every adapter's account readers by name.
func (t Table) Meters() map[string]Meter {
	out := map[string]Meter{}
	for _, a := range t {
		if m, ok := a.(Meterer); ok {
			for name, r := range m.Meters() {
				out[name] = r
			}
		}
	}
	return out
}

// MeterNames returns the names of every adapter's account readers, sorted.
func (t Table) MeterNames() []string {
	var out []string
	for name := range t.Meters() {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// KeptDirs returns the directories any adapter's backend keeps inside a
// working directory, each once, sorted. They are kept from a person whatever
// backend the agent runs on: a working directory may have been another's.
func (t Table) KeptDirs() []string {
	var out []string
	for _, a := range t {
		if k, ok := a.(Keeper); ok {
			for _, d := range k.KeptDirs() {
				if !slices.Contains(out, d) {
					out = append(out, d)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// Readiness is an adapter with a prerequisite beyond its ready prompt.
type Readiness interface {
	Ready(core.Profile, Launch) bool
}

// Ready checks the same prerequisite on launch, adoption and message delivery.
func (t Table) Ready(p core.Profile, l Launch) bool {
	r, ok := t[p.Backend].(Readiness)
	return !ok || r.Ready(p, l)
}

// TranscriptBinder claims a session's output before a follower starts. Two
// profiles can be loaded before either agent has claimed its working directory.
type TranscriptBinder interface{ BindTranscript(core.Profile) error }

func (t Table) BindTranscript(p core.Profile) error {
	if b, ok := t[p.Backend].(TranscriptBinder); ok {
		return b.BindTranscript(p)
	}
	return nil
}

// LaunchReporter adds backend-specific recovery instructions to a failed launch.
type LaunchReporter interface {
	LaunchError(core.Profile, error) error
}

func (t Table) LaunchError(p core.Profile, cause error) error {
	if r, ok := t[p.Backend].(LaunchReporter); ok {
		return r.LaunchError(p, cause)
	}
	return cause
}

// LoginReporter describes local login problems without forwarding provider output.
type LoginReporter interface{ LoginIssue(core.Profile) string }

func (t Table) LoginIssue(p core.Profile) string {
	if r, ok := t[p.Backend].(LoginReporter); ok {
		return r.LoginIssue(p)
	}
	return ""
}

// TaskTurns correlates an authenticated task report with a terminal
// transcript failure. Empty keys mean attribution is unavailable.
type TaskTurns interface {
	ReportTurn(meta map[string]any) string
	FailedTurn(core.Profile, core.TranscriptLocator, string, core.Entry) string
}

func (t Table) ReportTurn(p core.Profile, meta map[string]any) string {
	if a, ok := t[p.Backend].(TaskTurns); ok {
		return a.ReportTurn(meta)
	}
	return ""
}

func (t Table) FailedTurn(p core.Profile, rd core.TranscriptReader, source string, e core.Entry) string {
	if a, ok := t[p.Backend].(TaskTurns); ok {
		if locator, ok := rd.(core.TranscriptLocator); ok {
			return a.FailedTurn(p, locator, source, e)
		}
	}
	return ""
}

// ProvisionedLogin owns the private backend state created for a shared-login profile.
type ProvisionedLogin interface {
	ReleaseProvisioned(core.Profile) error
}
