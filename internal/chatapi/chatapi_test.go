package chatapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// fakeOps records each call it is given.
type fakeOps struct {
	calls    []string
	err      error
	agents   []Agent
	bindings []Binding
	// spawned is the name Spawn returns.
	spawned string
	killed  Killed
	// hold, when set, keeps Spawn waiting until it is closed; spawnCtx is its
	// context's error then.
	hold     chan struct{}
	spawnCtx error
	// untilDone keeps Spawn waiting until its context ends.
	untilDone bool
	// file is what File returns.
	file File
	// mode is what Mode returns.
	mode AgentMode
	// link is what BrowserLink returns.
	link BrowserLink
	// by is who each operation that is told was run by.
	by []By
	// tags, profiles, channels and claim are what the catalog and channel
	// operations return.
	tags     []Tag
	profiles []Profile
	channels []Channel
	claim    Claim
}

func (f *fakeOps) Agents(_ context.Context, by By) ([]Agent, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "agents")
	return f.agents, f.err
}

func (f *fakeOps) SetStream(_ context.Context, by By, agent, channel string, level int) error {
	f.by = append(f.by, by)
	f.calls = append(f.calls, strings.Join([]string{"stream", agent, channel, itoa(level)}, "|"))
	return f.err
}

func (f *fakeOps) View(_ context.Context, by By, agent, action string) error {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "view|"+agent+"|"+action)
	return f.err
}

func (f *fakeOps) Decide(_ context.Context, by By, id, decision, reason string) error {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "decide|"+id+"|"+decision+"|"+reason)
	return f.err
}

func (f *fakeOps) Choose(_ context.Context, by By, id, choice string) error {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "choose|"+id+"|"+choice)
	return f.err
}

func (f *fakeOps) Bind(_ context.Context, by By, b Binding) (Binding, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, strings.Join([]string{"bind", b.Agent, b.Stream, b.To, b.Level, b.Prefix}, "|"))
	if b.Stream == "" {
		b.Stream = "stdout"
	}
	b.From = "runtime"
	return b, f.err
}

func (f *fakeOps) Unbind(_ context.Context, by By, b Binding) (Binding, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, strings.Join([]string{"unbind", b.Agent, b.Stream, b.To}, "|"))
	return b, f.err
}

func (f *fakeOps) Bindings(_ context.Context, by By, agent string) ([]Binding, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "bindings|"+agent)
	return f.bindings, f.err
}

func (f *fakeOps) Spawn(ctx context.Context, by By, profile, name, channel string, takeOver bool, seed string, tags ...string) (string, error) {
	f.by = append(f.by, by)
	call := strings.Join([]string{"spawn", profile, name, channel}, "|")
	if takeOver {
		call += "|take-over"
	}
	if seed != "" {
		call += "|seed=" + seed
	}
	f.calls = append(f.calls, call)
	if f.hold != nil {
		<-f.hold
		f.spawnCtx = ctx.Err()
	}
	if f.untilDone {
		<-ctx.Done()
	}
	return f.spawned, f.err
}

func (f *fakeOps) Kill(_ context.Context, by By, name string, noCollect bool) (Killed, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, fmt.Sprintf("kill|%s|%t", name, noCollect))
	return f.killed, f.err
}

func (f *fakeOps) File(_ context.Context, by By, agent, path string) (File, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "file|"+agent+"|"+path)
	return f.file, f.err
}

func (f *fakeOps) BrowserLink(_ context.Context, by By, agent string) (BrowserLink, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "browser|"+agent)
	return f.link, f.err
}

func (f *fakeOps) Mode(_ context.Context, by By, agent, mode string) (AgentMode, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "mode|"+agent+"|"+mode)
	return f.mode, f.err
}

func (f *fakeOps) Tags(_ context.Context, by By) ([]Tag, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "tags")
	return f.tags, f.err
}

func (f *fakeOps) Profiles(_ context.Context, by By) ([]Profile, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "profiles")
	return f.profiles, f.err
}

func (f *fakeOps) Channels(_ context.Context, by By) ([]Channel, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "channels")
	return f.channels, f.err
}

func (f *fakeOps) ClaimChannel(_ context.Context, by By, c Channel) (Claim, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, strings.Join([]string{"claim", c.Name, c.Provider, c.Target, c.Owner}, "|"))
	return f.claim, f.err
}

func (f *fakeOps) RemoveChannel(_ context.Context, by By, name string) error {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "remove|"+name)
	return f.err
}

func (f *fakeOps) Control(_ context.Context, by By, action, name, path string) (Result, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, action+"|"+name+"|"+path)
	return Result{Reply: action + " " + name}, f.err
}

func itoa(n int) string { return string(rune('0' + n)) }

var (
	operator = Caller{Channel: "tg", By: By{Person: "alice", Operator: true}}
	other    = Caller{Channel: "tg", By: By{Person: "carol"}}
	// owner is a person who is not the operator and owns a channel.
	owner = Caller{Channel: "tg", By: By{Person: "bob"}, OwnsAChannel: true}
)

func TestIs(t *testing.T) {
	for text, want := range map[string]bool{
		"/pao":                true,
		"/pao help":           true,
		"  /pao stream a":     true,
		"/pao@mybot help":     true,
		"/pao\nhelp":          true,
		"/paohelp":            false,
		"pao help":            false,
		"hello /pao":          false,
		"@agent hi":           false,
		"/allow q1":           false,
		"":                    false,
		"/pao-something else": false,
	} {
		assert.Equal(t, want, Is(text), "%q", text)
	}
}

func TestTableMatchesReservedWords(t *testing.T) {
	got := Words()
	slices.Sort(got)
	want := slices.Clone(core.CommandWords)
	slices.Sort(want)
	assert.Equal(t, want, got, "every command word must be reserved as an agent name, and only those")
}

// The surface checks nothing of who asks (#1143): every command reaches its
// feature, as whoever sent it, the admin, a person who owns a channel and one
// who owns none alike. What they may not do, the feature refuses, in its own
// words.
func TestEveryCommandReachesItsFeatureAsWhoeverSentIt(t *testing.T) {
	lines := []string{
		"/pao agents", "/pao stream coder", "/pao view coder pause", "/pao bind coder group:team",
		"/pao unbind coder group:team", "/pao bindings", "/pao kill coder", "/pao mode coder",
		"/pao file coder a.txt", "/pao browser coder", "/pao allow q1", "/pao deny q1", "/pao choose p1 2",
		"/pao tags", "/pao profiles", "/pao channels", "/pao channel add mine tg private", "/pao channel remove mine",
		"/pao start coder", "/pao stop coder", "/pao restart coder", "/pao collect coder", "/pao harvest h1 a file",
	}
	for _, c := range []Caller{operator, owner, other} {
		// a person answers a gate question on their permission channel
		// (ADR-0160): the one thing the surface checks, as only it knows
		// where a command came from
		c.PermissionChannel = !c.Operator
		for _, text := range lines {
			ops := &fakeOps{err: apitypes.Wrap(apitypes.ErrForbidden, errors.New("refused by the feature"))}
			res := Run(context.Background(), ops, c, text)
			require.Len(t, ops.calls, 1, "%q from %s", text, c.Person)
			assert.Equal(t, []By{c.By}, ops.by, "%q is run as %s", text, c.Person)
			assert.Equal(t, "refused by the feature", res.Reply, "%q: the refusal is the feature's", text)
		}
	}
	// spawn runs in the background and tells its outcome later
	c, got := laterCaller()
	c.By = other.By
	ops := &fakeOps{}
	Run(context.Background(), ops, c, "/pao spawn helper --tag ops")
	<-got
	assert.Equal(t, []By{other.By}, ops.by, "a person's spawn is theirs, not the operator's")
}

func TestHelpIsFilteredByWhoAsks(t *testing.T) {
	all := Help(operator)
	for _, s := range table {
		assert.Contains(t, all, usage(s), "the operator's help lists %q", s.word)
	}
	some := Help(other)
	for _, s := range table {
		if s.who != whoAnyone {
			assert.NotContains(t, some, Prefix+" "+s.word+" ", "help for a non-operator who owns no channel lists %q", s.word)
		} else {
			assert.Contains(t, some, usage(s))
		}
	}
	assert.Equal(t, all, Run(context.Background(), &fakeOps{}, operator, "/pao").Reply)
	assert.Equal(t, all, Run(context.Background(), &fakeOps{}, operator, "/pao help").Reply)
	assert.Equal(t, "usage: /pao help", Run(context.Background(), &fakeOps{}, operator, "/pao help me").Reply)
}

func TestAddressing(t *testing.T) {
	for text, want := range map[string]core.Target{
		"/pao agent coder fix the build":         {Kind: core.ByName, Value: "coder"},
		"/pao tag ops fix the build":             {Kind: core.ByTag, Value: "ops"},
		"/pao coder fix the build":               {Kind: core.ByName, Value: "coder"},
		"/pao@bot coder fix the build":           {Kind: core.ByName, Value: "coder"},
		"/pao agent coder\nfix the build":        {Kind: core.ByName, Value: "coder"},
		"  /pao   agent   coder   fix the build": {Kind: core.ByName, Value: "coder"},
	} {
		for _, c := range []Caller{operator, other} {
			ops := &fakeOps{}
			res := Run(context.Background(), ops, c, text)
			require.NotNil(t, res.Address, "%q", text)
			assert.Equal(t, want, *res.Address, "%q", text)
			assert.Equal(t, "fix the build", res.Text, "%q", text)
			assert.Empty(t, res.Reply)
			assert.Empty(t, ops.calls)
		}
	}
	assert.Equal(t, "line one\n  line two", Run(context.Background(), &fakeOps{}, operator, "/pao agent coder line one\n  line two").Text)

	for _, text := range []string{"/pao agent", "/pao agent coder", "/pao tag ops", "/pao tag"} {
		res := Run(context.Background(), &fakeOps{}, operator, text)
		assert.Nil(t, res.Address, "%q", text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: /pao "), "%q: %q", text, res.Reply)
	}
	res := Run(context.Background(), &fakeOps{}, operator, "/pao coder")
	assert.Nil(t, res.Address)
	assert.Contains(t, res.Reply, `unknown command "coder"`)
}

func TestStream(t *testing.T) {
	for text, want := range map[string]string{
		"/pao stream coder":         "stream|coder|tg|0",
		"/pao stream coder 2":       "stream|coder|tg|2",
		"/pao stream coder local":   "stream|coder|local|0",
		"/pao stream coder local 3": "stream|coder|local|3",
		"/pao stream coder --clear": "stream|coder||0",
	} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.Equal(t, []string{want}, ops.calls, "%q", text)
		assert.NotEmpty(t, res.Reply)
		assert.Nil(t, res.Address)
	}
	for _, text := range []string{"/pao stream", "/pao stream coder local x", "/pao stream coder --nope", "/pao stream a b 1 2", "/pao stream coder --clear 2"} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.Empty(t, ops.calls, "%q", text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: /pao stream"), "%q: %q", text, res.Reply)
	}
}

func TestViewAndDecide(t *testing.T) {
	for text, want := range map[string]string{
		"/pao view coder pause":            "view|coder|pause",
		"/pao view coder resume":           "view|coder|resume",
		"/pao allow q3":                    "decide|q3|allow|",
		"/pao always q3":                   "decide|q3|always|",
		"/pao always q3 any":               "decide|q3|always|any",
		"/pao deny q3":                     "decide|q3|deny|",
		"/pao deny q3 not on main, please": "decide|q3|deny|not on main, please",
		"/pao choose n1.p2 2":              "choose|n1.p2|2",
		"/pao choose p2 leave":             "choose|p2|leave",
	} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.Equal(t, []string{want}, ops.calls, "%q", text)
		assert.NotEmpty(t, res.Reply)
	}
	for _, text := range []string{"/pao view coder", "/pao view coder stop", "/pao allow", "/pao allow q3 because", "/pao always", "/pao always q3 any more", "/pao deny", "/pao choose p2", "/pao choose p2 2 3"} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.Empty(t, ops.calls, "%q", text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: "), "%q: %q", text, res.Reply)
	}
}

func TestAgents(t *testing.T) {
	ops := &fakeOps{agents: []Agent{
		{Name: "wasp", State: "stopped"},
		{Name: "bee", Tags: []string{"ops", "team"}, State: "running"},
		{Name: "ant", State: "running", Mode: "auto"},
	}}
	res := Run(context.Background(), ops, operator, "/pao agents")
	assert.Equal(t, "agents you may reach:\nant: running; auto mode\nbee: running; tags ops, team\nwasp: stopped", res.Reply, "sorted by name, tags and a mode other than ask only where there are some")
	assert.Nil(t, res.Address)
	assert.Equal(t, []string{"agents"}, ops.calls)
	assert.Equal(t, "wasp", ops.agents[0].Name, "the operation's own list is not reordered")

	assert.Equal(t, "no agents you may reach", Run(context.Background(), &fakeOps{}, operator, "/pao agents").Reply)

	ops = &fakeOps{}
	assert.Equal(t, "usage: /pao agents", Run(context.Background(), ops, operator, "/pao agents bee").Reply)
	assert.Empty(t, ops.calls)

	assert.Contains(t, Help(other), Prefix+" agents")
	assert.Contains(t, Help(other), Prefix+" spawn")
	assert.Empty(t, ops.calls)
}

// An operation's failure is the reply, in the operation's own words, as the
// operator surface reports it.
func TestFailureIsTheOperationsOwnWords(t *testing.T) {
	ops := &fakeOps{err: errors.New(`no agent "coder"`)}
	for _, text := range []string{"/pao stream coder", "/pao view coder pause", "/pao allow q1", "/pao agents"} {
		assert.Equal(t, `no agent "coder"`, Run(context.Background(), ops, operator, text).Reply, "%q", text)
	}
}

// Log channels are withdrawn, and with them the command that paused one: log
// is no command word, so it is read as an agent's name.
func TestLogIsNoCommand(t *testing.T) {
	ops := &fakeOps{}
	got := Run(context.Background(), ops, operator, "/pao log coder pause")
	require.NotNil(t, got.Address)
	assert.Equal(t, core.Target{Kind: core.ByName, Value: "log"}, *got.Address)
	assert.Empty(t, ops.calls)
	assert.NotContains(t, Help(operator), Prefix+" log ")
}

func TestBind(t *testing.T) {
	for text, want := range map[string]struct{ call, reply string }{
		"/pao bind coder group:team":                 {"bind|coder||group:team||", "group:team follows coder's stdout"},
		"/pao bind coder group:team 2":               {"bind|coder||group:team|2|", "group:team follows coder's stdout at level 2"},
		"/pao bind coder group:team log":             {"bind|coder||group:team|log|", "group:team follows coder's stdout at level log"},
		"/pao bind coder group:team 2 TA:":           {"bind|coder||group:team|2|TA:", `group:team follows coder's stdout at level 2, prefix "TA:"`},
		"/pao bind coder group:team Team A:":         {"bind|coder||group:team||Team A:", `group:team follows coder's stdout, prefix "Team A:"`},
		"/pao bind coder private:alice stderr":       {"bind|coder|stderr|private:alice||", "private:alice follows coder's stderr"},
		"/pao bind coder private:alice stdout 3 C:":  {"bind|coder|stdout|private:alice|3|C:", `private:alice follows coder's stdout at level 3, prefix "C:"`},
		"/pao bind coder private:alice stderr 3":     {"bind|coder|stderr|private:alice|3|", "private:alice follows coder's stderr at level 3"},
		"  /pao   bind   coder   group:team   2   T": {"bind|coder||group:team|2|T", `group:team follows coder's stdout at level 2, prefix "T"`},
	} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.Equal(t, []string{want.call}, ops.calls, "%q", text)
		assert.Equal(t, want.reply, res.Reply, "%q", text)
		assert.Nil(t, res.Address)
	}
	for _, text := range []string{"/pao bind", "/pao bind coder"} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.Empty(t, ops.calls, "%q", text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: /pao bind "), "%q: %q", text, res.Reply)
	}
	res := Run(context.Background(), &fakeOps{err: errors.New("no admitted group is named \"x\"")}, operator, "/pao bind coder group:x")
	assert.Equal(t, `no admitted group is named "x"`, res.Reply, "a refusal is said as the operation says it")
}

func TestUnbind(t *testing.T) {
	for text, want := range map[string]struct{ call, reply string }{
		"/pao unbind coder group:team":           {"unbind|coder||group:team", "group:team no longer follows coder's stdout"},
		"/pao unbind coder private:alice stderr": {"unbind|coder|stderr|private:alice", "private:alice no longer follows coder's stderr"},
		"/pao unbind coder group:team stdout":    {"unbind|coder|stdout|group:team", "group:team no longer follows coder's stdout"},
	} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.Equal(t, []string{want.call}, ops.calls, "%q", text)
		assert.Equal(t, want.reply, res.Reply, "%q", text)
	}
	for _, text := range []string{"/pao unbind", "/pao unbind coder", "/pao unbind coder group:team stdin", "/pao unbind coder group:team stderr x"} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.Empty(t, ops.calls, "%q", text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: /pao unbind "), "%q: %q", text, res.Reply)
	}
}

func TestBindings(t *testing.T) {
	ops := &fakeOps{bindings: []Binding{
		{Agent: "coder", Stream: "stdout", To: "group:team", Level: "2", From: "config"},
		{Agent: "coder", Stream: "stderr", To: "private:alice", From: "runtime"},
		{Agent: "coder", Stream: "stdout", To: "channel:local", Level: "log", Prefix: "C:", From: "runtime"},
	}}
	res := Run(context.Background(), ops, operator, "/pao bindings coder")
	assert.Equal(t, []string{"bindings|coder"}, ops.calls)
	assert.Equal(t, "standing bindings:\n"+
		"group:team follows coder's stdout at level 2 (config)\n"+
		"private:alice follows coder's stderr (runtime)\n"+
		`channel:local follows coder's stdout at level log, prefix "C:" (runtime)`, res.Reply)

	ops = &fakeOps{}
	res = Run(context.Background(), ops, operator, "/pao bindings")
	assert.Equal(t, []string{"bindings|"}, ops.calls)
	assert.Equal(t, "no standing bindings", res.Reply)

	res = Run(context.Background(), &fakeOps{}, operator, "/pao bindings a b")
	assert.True(t, strings.HasPrefix(res.Reply, "usage: /pao bindings"), res.Reply)
}

// laterCaller is the operator, with a later answer that lands on the channel
// returned.
func laterCaller() (Caller, <-chan string) {
	got := make(chan string, 1)
	c := operator
	c.Later = func(_ context.Context, text string) { got <- text }
	return c, got
}

func TestSpawnIsAnsweredAtOnceAndToldItsOutcomeLater(t *testing.T) {
	for name, c := range map[string]struct {
		text    string
		spawned string
		err     error
		call    string
		later   string
	}{
		"ready": {"/pao spawn helper", "helper-1", nil, "spawn|helper||tg",
			"helper-1 is ready, spawned from profile helper"},
		"named": {"/pao spawn helper scout", "scout", nil, "spawn|helper|scout|tg",
			"scout is ready, spawned from profile helper"},
		"not ready": {"/pao spawn helper", "helper-1", errors.New("no prompt after 60s"), "spawn|helper||tg",
			"helper-1 was created from profile helper but is not ready: no prompt after 60s\nkill it with /pao kill helper-1"},
		"failed": {"/pao spawn nope", "", errors.New(`no profile "nope"`), "spawn|nope||tg",
			`spawn from profile nope failed: no profile "nope"`},
		"take over": {"/pao spawn helper --take-over", "helper-1", nil, "spawn|helper||tg|take-over",
			"helper-1 is ready, spawned from profile helper"},
		"named, take over": {"/pao spawn helper scout --take-over", "scout", nil, "spawn|helper|scout|tg|take-over",
			"scout is ready, spawned from profile helper"},
		"seeded": {"/pao spawn helper --seed latest", "helper-1", nil, "spawn|helper||tg|seed=latest",
			"helper-1 is ready, spawned from profile helper"},
		"named, seeded, take over": {"/pao spawn helper scout --seed helper-20261209t120000z-abcdef --take-over", "scout", nil, "spawn|helper|scout|tg|take-over|seed=helper-20261209t120000z-abcdef",
			"scout is ready, spawned from profile helper"},
		"take over, seeded": {"/pao spawn helper --take-over --seed latest", "helper-1", nil, "spawn|helper||tg|take-over|seed=latest",
			"helper-1 is ready, spawned from profile helper"},
	} {
		ops := &fakeOps{spawned: c.spawned, err: c.err}
		caller, later := laterCaller()
		res := Run(context.Background(), ops, caller, c.text)
		assert.Contains(t, res.Reply, "spawning an agent from profile", name)
		select {
		case got := <-later:
			assert.Equal(t, c.later, got, name)
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: no later answer", name)
		}
		assert.Equal(t, []string{c.call}, ops.calls, "%s: spawned on the caller's channel", name)
	}
}

func TestSpawnRunsAfterTheCommandsContextEnds(t *testing.T) {
	ops := &fakeOps{spawned: "helper-1", hold: make(chan struct{})}
	caller, later := laterCaller()
	ctx, cancel := context.WithCancel(context.Background())
	Run(ctx, ops, caller, "/pao spawn helper")
	cancel()
	close(ops.hold)
	assert.Equal(t, "helper-1 is ready, spawned from profile helper", <-later)
	assert.NoError(t, ops.spawnCtx, "the spawn's context outlives the command's")
}

func TestASpawnThatRunsOutItsTimeIsStillTold(t *testing.T) {
	defer func(d time.Duration) { spawnTimeout = d }(spawnTimeout)
	spawnTimeout = 50 * time.Millisecond
	ops := &fakeOps{spawned: "helper-1", err: context.DeadlineExceeded, untilDone: true}
	caller, _ := laterCaller()
	told := make(chan error, 1)
	caller.Later = func(ctx context.Context, _ string) { told <- ctx.Err() }
	Run(context.Background(), ops, caller, "/pao spawn helper")
	select {
	case err := <-told:
		assert.NoError(t, err, "the outcome is sent on a context the spawn's bound did not end")
	case <-time.After(5 * time.Second):
		t.Fatal("no later answer")
	}
}

func TestSpawnAndKillUsage(t *testing.T) {
	caller, _ := laterCaller()
	for _, text := range []string{"/pao spawn", "/pao spawn a b c", "/pao kill", "/pao kill a b"} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, caller, text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: "), "%q: %s", text, res.Reply)
		assert.Empty(t, ops.calls, "%q", text)
	}
	ops := &fakeOps{}
	res := Run(context.Background(), ops, operator, "/pao spawn helper")
	assert.Equal(t, "spawn is not available on this channel", res.Reply, "no later answer, no spawn")
	assert.Empty(t, ops.calls)
}

// A spawn's flags that can't be read are answered with its usage, and nothing
// is spawned.
func TestASpawnWithFlagsItCannotReadIsAnsweredWithItsUsage(t *testing.T) {
	caller, _ := laterCaller()
	for name, text := range map[string]string{
		"seed with no value":         "/pao spawn helper --seed",
		"seed followed by a flag":    "/pao spawn helper --seed --take-over",
		"seed given twice":           "/pao spawn helper --seed latest --seed latest",
		"take over given twice":      "/pao spawn helper --take-over --take-over",
		"a flag pao doesn't know":    "/pao spawn helper --fresh",
		"a name after a flag":        "/pao spawn helper --seed latest scout",
		"a profile after a flag":     "/pao spawn --take-over helper",
		"only a seed, no profile":    "/pao spawn --seed latest",
		"a seed value that's a flag": "/pao spawn helper --seed --seed",
	} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, caller, text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: "), "%s: %s", name, res.Reply)
		assert.Empty(t, ops.calls, name)
	}
}

func TestKill(t *testing.T) {
	ops := &fakeOps{killed: Killed{Harvest: "h1"}}
	res := Run(context.Background(), ops, operator, "/pao kill scout")
	assert.Equal(t, "scout is killed; its outputs are harvested as h1", res.Reply)
	assert.False(t, res.Private, "a reply that lists no files is answered where it was asked")
	assert.Equal(t, []string{"kill|scout|false"}, ops.calls)

	ops = &fakeOps{killed: Killed{Harvest: "h2", Report: "harvested 1 file(s)", WorkdirKept: true}}
	res = Run(context.Background(), ops, operator, "/pao kill scout")
	assert.Equal(t, "scout is killed; its outputs are harvested as h2\nharvested 1 file(s)\nthe workdir was kept", res.Reply)
	assert.True(t, res.Private, "the report lists the harvested files, so it is the caller's alone")

	ops = &fakeOps{err: apitypes.Wrap(apitypes.ErrNotFound, errors.New(`no agent you may reach`))}
	assert.Equal(t, `no agent you may reach`, Run(context.Background(), ops, operator, "/pao kill coder").Reply)
}

// A start, stop, restart, kill, collect or harvest that fails on the node may
// name files there by their absolute paths, so the node logs why and the
// caller alone is told that it failed; a refusal keeps its own words where it
// was asked.
func TestAFailureOnTheNodesDiskNamesNoFile(t *testing.T) {
	const secret = "/srv/node/harvests/h1/files/a file"
	failures := []error{
		fmt.Errorf("harvest h1: %w", &fs.PathError{Op: "open", Path: secret, Err: fs.ErrNotExist}),
		fmt.Errorf("harvest h1: %w", &os.LinkError{Op: "rename", Old: secret, New: secret + ".new", Err: fs.ErrPermission}),
		// an error that names a path in its own words, with no typed path in it
		fmt.Errorf("harvest h1: transcript %s is not a regular file", secret),
	}
	for _, err := range failures {
		for _, cmd := range []string{"kill coder", "collect coder", "harvest h1", "harvest h1 a file"} {
			res := Run(context.Background(), &fakeOps{err: err}, owner, "/pao "+cmd)
			assert.NotContains(t, res.Reply, secret, cmd)
			assert.Contains(t, res.Reply, "failed on the node; the admin can read why in the node's log", cmd)
			assert.True(t, res.Private, cmd)
		}
	}
	res := Run(context.Background(), &fakeOps{err: apitypes.Wrap(apitypes.ErrNotFound, errors.New("no harvest h1 you may read"))}, owner, "/pao harvest h1 a file")
	assert.Equal(t, "no harvest h1 you may read", res.Reply)
	assert.False(t, res.Private)

	// a failed kill still says it can be retried
	res = Run(context.Background(), &fakeOps{err: failures[0]}, owner, "/pao kill coder")
	assert.Contains(t, res.Reply, "the kill can be retried")

	// a start, stop or restart whose terminal session fails names its socket
	const socket = "/srv/node/run/tmux.sock"
	sockErr := fmt.Errorf("tmux new-session: error connecting to %s (Permission denied)", socket)
	for _, cmd := range []string{"start coder", "stop coder", "restart coder"} {
		res := Run(context.Background(), &fakeOps{err: sockErr}, owner, "/pao "+cmd)
		assert.NotContains(t, res.Reply, socket, cmd)
		assert.Contains(t, res.Reply, "failed on the node; the admin can read why in the node's log", cmd)
		assert.NotContains(t, res.Reply, "retried", cmd)
		assert.True(t, res.Private, cmd)

		res = Run(context.Background(), &fakeOps{err: apitypes.Wrap(apitypes.ErrConflict, errors.New("coder is already running"))}, owner, "/pao "+cmd)
		assert.Equal(t, "coder is already running", res.Reply, cmd)
		assert.False(t, res.Private, cmd)
	}

	// a start or restart that times out waiting for the agent says so
	for _, cmd := range []string{"start coder", "restart coder"} {
		res := Run(context.Background(), &fakeOps{err: apitypes.Wrap(apitypes.ErrNotReady, errors.New(`agent "coder" not ready after 30s`))}, owner, "/pao "+cmd)
		assert.Equal(t, `agent "coder" not ready after 30s`, res.Reply, cmd)
		assert.False(t, res.Private, cmd)
	}
}

// An end without collecting is asked with --no-collect, and says nothing was
// kept (ADR-0092).
func TestKillWithoutCollecting(t *testing.T) {
	ops := &fakeOps{killed: Killed{NotCollected: true}}
	assert.Equal(t, "scout is ended without collecting; nothing it made was kept", Run(context.Background(), ops, operator, "/pao kill scout --no-collect").Reply)
	assert.Equal(t, []string{"kill|scout|true"}, ops.calls)

	ops = &fakeOps{killed: Killed{NotCollected: true, WorkdirKept: true}}
	assert.Equal(t, "scout is ended without collecting; nothing it made was kept\nthe workdir could not be removed, so it was kept",
		Run(context.Background(), ops, operator, "/pao kill scout --no-collect").Reply)

	for _, text := range []string{"/pao kill scout --collect", "/pao kill scout --no-collect x", "/pao kill"} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: "), "%s: %s", text, res.Reply)
		assert.Empty(t, ops.calls, text)
	}
}

// A person answers their agents' gate questions only on their permission
// channel (ADR-0160); elsewhere the answer never reaches the gate.
func TestAPersonAnswersOnlyOnTheirPermissionChannel(t *testing.T) {
	for _, text := range []string{"/pao allow q1", "/pao always q1", "/pao deny q1"} {
		ops := &fakeOps{}
		assert.Equal(t, "answer on your permission channel", Run(context.Background(), ops, other, text).Reply, text)
		assert.Empty(t, ops.calls, text)
		c := other
		c.PermissionChannel = true
		Run(context.Background(), ops, c, text)
		assert.Len(t, ops.calls, 1, text)
	}
}

// The lifecycle words and harvest reach Control with their agent, or a
// harvest's id and the path of a file in it, spaces and all.
func TestControlReachesTheFeature(t *testing.T) {
	ops := &fakeOps{}
	for _, text := range []string{"/pao start a", "/pao stop a", "/pao restart a", "/pao collect a", "/pao harvest h1", "/pao harvest h1 a file"} {
		Run(context.Background(), ops, other, text)
	}
	assert.Equal(t, []string{"start|a|", "stop|a|", "restart|a|", "collect|a|", "harvest|h1|", "harvest|h1|a file"}, ops.calls)
	for _, text := range []string{"/pao start", "/pao stop a b", "/pao harvest"} {
		assert.True(t, strings.HasPrefix(Run(context.Background(), &fakeOps{}, other, text).Reply, "usage: "), text)
	}
}

func TestPeopleCanSpawnAndKill(t *testing.T) {
	caller, result := laterCaller()
	caller.By = other.By
	require.Contains(t, Run(context.Background(), &fakeOps{}, caller, "/pao spawn helper").Reply, "spawning")
	<-result
	const text = "/pao kill scout"
	ops := &fakeOps{}
	Run(context.Background(), ops, other, text)
	assert.Equal(t, []string{"kill|scout|false"}, ops.calls)
}

func TestFileSendsAFileToWhoeverMayAddressTheAgent(t *testing.T) {
	ops := &fakeOps{file: File{Name: "a b.md", Data: []byte("x")}}
	for _, c := range []Caller{operator, other} {
		res := Run(context.Background(), ops, c, "/pao file vault notes/a b.md")
		require.NotNil(t, res.File, "not for the operator alone (ADR-0052 point 2)")
		assert.Equal(t, "a b.md", res.File.Name)
		assert.Equal(t, "notes/a b.md from vault", res.Reply)
	}
	assert.Equal(t, []string{"file|vault|notes/a b.md", "file|vault|notes/a b.md"}, ops.calls, "the path is the rest of the line, spaces kept")

	ops = &fakeOps{err: errors.New("no file \"x\" for agent \"vault\" that you may have")}
	res := Run(context.Background(), ops, operator, "/pao file vault x")
	assert.Nil(t, res.File)
	assert.Equal(t, ops.err.Error(), res.Reply, "the refusal is the operation's own words")

	res = Run(context.Background(), &fakeOps{}, operator, "/pao file vault")
	assert.Equal(t, "usage: /pao file <agent> <path>", res.Reply)
	assert.Contains(t, Help(other), "/pao file", "listed for a caller who is not the operator too")
}

func TestBrowserSendsTheOperatorAFreshLinkPrivately(t *testing.T) {
	ctx := context.Background()
	link := "http://view.example:6080/v/00ff/"
	ops := &fakeOps{link: BrowserLink{URL: link, Expires: time.Now().Add(10*time.Minute + 20*time.Second)}}
	res := Run(ctx, ops, operator, "/pao browser vault")
	assert.True(t, res.Private, "the link goes to the caller alone, never to a group")
	assert.Contains(t, res.Reply, link)
	assert.Contains(t, res.Reply, "vault's browser, for the next 10 minutes (until "+ops.link.Expires.UTC().Format("15:04")+" UTC)")
	assert.Equal(t, []string{"browser|vault"}, ops.calls)

	ops = &fakeOps{err: errors.New(`no browser of agent "vault" to show you`)}
	res = Run(ctx, ops, operator, "/pao browser vault")
	assert.Equal(t, ops.err.Error(), res.Reply, "the refusal is the operation's own words")
	assert.False(t, res.Private, "a refusal carries no link, and is answered where it was asked")

	ops = &fakeOps{link: BrowserLink{URL: link, Expires: time.Now().Add(time.Hour)}}
	for _, text := range []string{"/pao browser", "/pao browser vault now"} {
		res = Run(ctx, ops, operator, text)
		assert.Equal(t, "usage: /pao browser <agent>", res.Reply)
		assert.False(t, res.Private)
	}
	res = Run(ctx, ops, other, "/pao browser vault")
	assert.Contains(t, res.Reply, link)
	assert.True(t, res.Private)
	assert.Equal(t, []string{"browser|vault"}, ops.calls)
	assert.Contains(t, Help(operator), "/pao browser <agent>")
	assert.Contains(t, Help(other), "/pao browser")
}

func TestModeShowsAndSetsAnAgentsMode(t *testing.T) {
	ctx := context.Background()
	ops := &fakeOps{mode: AgentMode{Set: "auto", Mode: "auto"}}
	assert.Equal(t, "coder is set to auto mode", Run(ctx, ops, operator, "/pao mode coder").Reply)
	assert.Equal(t, "coder is set to auto mode, from its next action", Run(ctx, ops, operator, "/pao mode coder auto").Reply)
	assert.Equal(t, []string{"mode|coder|", "mode|coder|auto"}, ops.calls)

	ops = &fakeOps{mode: AgentMode{Set: "auto", Mode: "ask", From: []string{"careful"}}}
	assert.Equal(t, "coder is set to auto mode; in effect it is ask, from tag careful", Run(ctx, ops, operator, "/pao mode coder").Reply)
	ops = &fakeOps{mode: AgentMode{Mode: "plan", From: []string{"a", "b"}}}
	assert.Equal(t, "coder has no mode of its own; in effect it is plan, from tags a, b", Run(ctx, ops, operator, "/pao mode coder").Reply)
	ops = &fakeOps{mode: AgentMode{Mode: "ask"}}
	assert.Equal(t, "coder has no mode of its own, so it asks", Run(ctx, ops, operator, "/pao mode coder").Reply)
	ops = &fakeOps{mode: AgentMode{Set: "auto", Mode: "auto", Unconfined: true}}
	assert.Equal(t, "coder is set to auto mode; its session was not started confined, so it is asked as in ask mode until it is", Run(ctx, ops, operator, "/pao mode coder").Reply)

	ops = &fakeOps{err: errors.New(`mode "yolo" is not one of ask, auto, plan`)}
	assert.Equal(t, `mode "yolo" is not one of ask, auto, plan`, Run(ctx, ops, operator, "/pao mode coder yolo").Reply)

	ops = &fakeOps{}
	assert.Contains(t, Run(ctx, ops, operator, "/pao mode").Reply, "usage: /pao mode")
	assert.Contains(t, Run(ctx, ops, operator, "/pao mode coder auto now").Reply, "usage: /pao mode")
	Run(ctx, ops, other, "/pao mode coder auto")
	assert.Equal(t, []string{"mode|coder|auto"}, ops.calls)
	assert.Contains(t, Help(other), "/pao mode", "a person sets their own agents' modes (ADR-0160)")
}

func TestTagsProfilesAndChannelsAreListed(t *testing.T) {
	ctx := context.Background()
	ops := &fakeOps{
		tags:     []Tag{{Name: "ops", Registered: true, Carried: true}, {Name: "mine", Registered: true}, {Name: "loose"}},
		profiles: []Profile{{Name: "coder", Backend: "claude-code", Model: "opus", Description: "writes code"}, {Name: "plain", Backend: "codex"}},
		channels: []Channel{{Name: "tg", Provider: "bot", Owner: "bob", Target: "private", Applied: true}, {Name: "team", Provider: "bot", Owner: "bob", Target: "-100"}},
	}
	assert.Equal(t, "tags you hold:\nops: carried by an agent\nmine\nloose: not defined on this node", Run(ctx, ops, other, "/pao tags").Reply)
	assert.Equal(t, "profiles you may launch an agent from:\ncoder: claude-code, opus; writes code\nplain: codex", Run(ctx, ops, other, "/pao profiles").Reply)
	assert.Equal(t, "channels you manage:\ntg: bob's, private on bot\nteam: bob's, -100 on bot; applied when pao next starts", Run(ctx, ops, other, "/pao channels").Reply)

	empty := &fakeOps{}
	assert.Equal(t, "you hold no tags", Run(ctx, empty, other, "/pao tags").Reply)
	assert.Equal(t, "no profiles you may launch an agent from", Run(ctx, empty, other, "/pao profiles").Reply)
	assert.Equal(t, "no channels you manage", Run(ctx, empty, other, "/pao channels").Reply)
	for _, text := range []string{"/pao tags x", "/pao profiles x", "/pao channels x"} {
		assert.True(t, strings.HasPrefix(Run(ctx, empty, other, text).Reply, "usage: "), text)
	}
}

// A list of what is the caller's own is sent to them alone, also when they ask
// in a group: an admin's /pao channels names every owner and conversation
// (#1143). Its failure and its usage are not the caller's to keep.
func TestAListOfTheCallersOwnIsSentPrivately(t *testing.T) {
	ctx := context.Background()
	ops := &fakeOps{
		agents:   []Agent{{Name: "wasp", State: "running"}},
		tags:     []Tag{{Name: "ops", Registered: true}},
		profiles: []Profile{{Name: "coder", Backend: "codex"}},
		channels: []Channel{{Name: "tg", Provider: "bot", Owner: "bob", Target: "private", Applied: true}},
	}
	for _, text := range []string{"/pao agents", "/pao tags", "/pao profiles", "/pao channels"} {
		for _, c := range []Caller{operator, other} {
			assert.True(t, Run(ctx, ops, c, text).Private, "%s by %+v", text, c.By)
			assert.True(t, Run(ctx, &fakeOps{}, c, text).Private, "%s, empty, by %+v", text, c.By)
		}
		assert.False(t, Run(ctx, ops, other, text+" x").Private, "%s usage", text)
		// an error can name the caller's own agents, channels or files: it
		// is theirs alone too
		for _, c := range []Caller{operator, other} {
			res := Run(ctx, &fakeOps{err: errors.New("failed")}, c, text)
			assert.Equal(t, "failed", res.Reply, text)
			assert.True(t, res.Private, "%s error by %+v", text, c.By)
		}
	}
}

func TestChannelAddGivesTheClaimPrivatelyAndRemoveRemoves(t *testing.T) {
	ctx := context.Background()
	exp := time.Date(2030, 1, 2, 3, 4, 0, 0, time.UTC)
	ops := &fakeOps{claim: Claim{Token: "ABCD", Expires: exp}}
	res := Run(ctx, ops, other, "/pao channel add home bot private")
	assert.True(t, res.Private)
	assert.Equal(t, "to define channel home, post this in its conversation before 2030-01-02 03:04 UTC:\n/claim ABCD", res.Reply)
	res = Run(ctx, ops, operator, "/pao channel add fam bot -100 carol")
	assert.Equal(t, "to define channel fam, carol posts this in its conversation before 2030-01-02 03:04 UTC:\n/claim ABCD", res.Reply)
	res = Run(ctx, ops, operator, "/pao channel add open bot -100")
	assert.Contains(t, res.Reply, "whoever will own it posts this")
	assert.Contains(t, Run(ctx, ops, other, "/pao channel remove home").Reply, "channel home is removed")
	assert.Equal(t, []string{"claim|home|bot|private|", "claim|fam|bot|-100|carol", "claim|open|bot|-100|", "remove|home"}, ops.calls)

	for _, text := range []string{"/pao channel", "/pao channel add a b", "/pao channel remove", "/pao channel drop a", "/pao channel add a b c d e"} {
		assert.True(t, strings.HasPrefix(Run(ctx, &fakeOps{}, other, text).Reply, "usage: /pao channel"), text)
	}
	assert.True(t, Run(ctx, ops, other, "/pao channel remove home").Private, "a removal is answered privately")
	failed := &fakeOps{err: errors.New(`no channel "x" of yours`)}
	res = Run(ctx, failed, other, "/pao channel remove x")
	assert.Equal(t, `no channel "x" of yours`, res.Reply)
	assert.True(t, res.Private, "a refusal is answered privately")
	res = Run(ctx, failed, other, "/pao channel add x bot private")
	assert.NotContains(t, res.Reply, "/claim", "a refusal carries no token")
	assert.True(t, res.Private, "a refusal is answered privately")
}

// A node that offers no start, stop or restart from chat says so in its own
// words, not as a failure on the node.
func TestANodeWithoutLifecycleSaysSo(t *testing.T) {
	for _, cmd := range []string{"start coder", "stop coder", "restart coder"} {
		res := Run(context.Background(), Features{}, owner, "/pao "+cmd)
		assert.Equal(t, "agent control is not available on this node", res.Reply, cmd)
		assert.False(t, res.Private, cmd)
	}
}
