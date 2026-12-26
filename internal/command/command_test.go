package command

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
}

func (f *fakeOps) Agents(context.Context) ([]Agent, error) {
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

func (f *fakeOps) Log(_ context.Context, by By, agent, action string) error {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "log|"+agent+"|"+action)
	return f.err
}

func (f *fakeOps) Decide(_ context.Context, id, decision, reason string) error {
	f.calls = append(f.calls, "decide|"+id+"|"+decision+"|"+reason)
	return f.err
}

func (f *fakeOps) Choose(_ context.Context, id, choice string) error {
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

func (f *fakeOps) Spawn(ctx context.Context, profile, name, channel string, takeOver bool, seed string, tags ...string) (string, error) {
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

func (f *fakeOps) Kill(_ context.Context, name string, noCollect bool) (Killed, error) {
	f.calls = append(f.calls, fmt.Sprintf("kill|%s|%t", name, noCollect))
	return f.killed, f.err
}

func (f *fakeOps) File(_ context.Context, by By, agent, path string) (File, error) {
	f.by = append(f.by, by)
	f.calls = append(f.calls, "file|"+agent+"|"+path)
	return f.file, f.err
}

func (f *fakeOps) BrowserLink(_ context.Context, agent string) (BrowserLink, error) {
	f.calls = append(f.calls, "browser|"+agent)
	return f.link, f.err
}

func (f *fakeOps) Mode(_ context.Context, agent, mode string) (AgentMode, error) {
	f.calls = append(f.calls, "mode|"+agent+"|"+mode)
	return f.mode, f.err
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
		"/pao log coder pause":             "log|coder|pause",
		"/pao log coder resume":            "log|coder|resume",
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
	for _, text := range []string{"/pao view coder", "/pao view coder stop", "/pao log coder", "/pao log coder stop", "/pao allow", "/pao allow q3 because", "/pao always", "/pao always q3 any more", "/pao deny", "/pao choose p2", "/pao choose p2 2 3"} {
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

	assert.Contains(t, Run(context.Background(), ops, other, "/pao agents").Reply, `unknown command "agents"`, "operator-only in the first build")
	assert.NotContains(t, Help(other), Prefix+" agents")
	assert.Empty(t, ops.calls)
}

// An operation's failure is the reply, in the operation's own words, as the
// operator surface reports it.
func TestFailureIsTheOperationsOwnWords(t *testing.T) {
	ops := &fakeOps{err: errors.New(`no agent "coder"`)}
	for _, text := range []string{"/pao stream coder", "/pao view coder pause", "/pao log coder pause", "/pao allow q1", "/pao agents"} {
		assert.Equal(t, `no agent "coder"`, Run(context.Background(), ops, operator, text).Reply, "%q", text)
	}
}

// A steering command from a caller who is not the operator is answered exactly
// as a word that is no command at all, and nothing is run.
func TestOnlyTheOperatorAnswersAMenu(t *testing.T) {
	for _, text := range []string{"/pao choose p1 2", "/pao choose p1 stop"} {
		ops := &fakeOps{}
		Run(context.Background(), ops, other, text)
		assert.Empty(t, ops.calls, "%q from someone else reaches nothing", text)
	}
}

func TestOperatorCommandsRefusedAsUnknown(t *testing.T) {
	for _, s := range table {
		if s.who == whoAnyone {
			continue
		}
		ops := &fakeOps{}
		got := Run(context.Background(), ops, other, "/pao "+s.word)
		assert.Empty(t, ops.calls, s.word)
		assert.Equal(t, strings.ReplaceAll(Run(context.Background(), ops, other, "/pao nosuchword").Reply, "nosuchword", s.word), got.Reply, s.word)
	}
}

func TestAnOwnerIsOfferedAChannelsSteeringAndNotTheOperatorsCommands(t *testing.T) {
	help := Help(owner)
	for _, s := range table {
		if s.who == whoOperator {
			assert.NotContains(t, help, Prefix+" "+s.word+" ", "an owner's help lists %q", s.word)
			ops := &fakeOps{}
			got := Run(context.Background(), ops, owner, "/pao "+s.word+" a b")
			assert.Empty(t, ops.calls, s.word)
			assert.Contains(t, got.Reply, fmt.Sprintf("unknown command %q", s.word), s.word)
			continue
		}
		assert.Contains(t, help, usage(s), "an owner's help lists %q", s.word)
	}
	for _, text := range []string{"/pao stream coder", "/pao bind coder group:team", "/pao unbind coder group:team", "/pao bindings", "/pao view coder pause", "/pao log coder pause", "/pao file coder a.txt"} {
		ops := &fakeOps{}
		Run(context.Background(), ops, owner, text)
		require.Len(t, ops.calls, 1, text)
		assert.Equal(t, []By{{Person: "bob"}}, ops.by, "%q is run as the person who sent it, not as the operator", text)
	}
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

func TestBindingCommandsAreTheOperatorsOnly(t *testing.T) {
	for _, text := range []string{"/pao bind coder group:team", "/pao unbind coder group:team", "/pao bindings"} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, other, text)
		assert.Empty(t, ops.calls, "%q", text)
		assert.Contains(t, res.Reply, "unknown command", "%q", text)
	}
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
	assert.Equal(t, "scout is killed; its outputs are harvested as h1", Run(context.Background(), ops, operator, "/pao kill scout").Reply)
	assert.Equal(t, []string{"kill|scout|false"}, ops.calls)

	ops = &fakeOps{killed: Killed{Harvest: "h2", Report: "harvested 1 file(s)", WorkdirKept: true}}
	assert.Equal(t, "scout is killed; its outputs are harvested as h2\nharvested 1 file(s)\nthe workdir was kept",
		Run(context.Background(), ops, operator, "/pao kill scout").Reply)

	ops = &fakeOps{err: errors.New(`"coder" is not a temporary agent`)}
	assert.Equal(t, `"coder" is not a temporary agent`, Run(context.Background(), ops, operator, "/pao kill coder").Reply)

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

	ops = &fakeOps{killed: Killed{NotCollected: true, WorkdirRetained: true}}
	assert.Equal(t, "scout is ended without collecting; nothing it made was kept\nits working directory was left in place",
		Run(context.Background(), ops, operator, "/pao kill scout --no-collect").Reply)

	for _, text := range []string{"/pao kill scout --collect", "/pao kill scout --no-collect x", "/pao kill"} {
		ops := &fakeOps{}
		res := Run(context.Background(), ops, operator, text)
		assert.True(t, strings.HasPrefix(res.Reply, "usage: "), "%s: %s", text, res.Reply)
		assert.Empty(t, ops.calls, text)
	}
}

func TestSpawnAndKillAreTheOperatorsOnly(t *testing.T) {
	for _, text := range []string{"/pao spawn helper", "/pao kill scout"} {
		ops := &fakeOps{}
		c := other
		c.Later = func(context.Context, string) { t.Errorf("%q told a non-operator", text) }
		res := Run(context.Background(), ops, c, text)
		assert.Empty(t, ops.calls, "%q", text)
		assert.Contains(t, res.Reply, "unknown command", "%q", text)
	}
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
	assert.NotContains(t, res.Reply, link, "only the operator may ask for one")
	assert.Contains(t, res.Reply, `unknown command "browser"`)
	assert.False(t, res.Private)
	assert.Empty(t, ops.calls)
	assert.Contains(t, Help(operator), "/pao browser <agent>")
	assert.NotContains(t, Help(other), "/pao browser")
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
	assert.Empty(t, ops.calls, "only the operator")
}
