package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// fakeExec offers one exec tool per tag and records each run; a run blocks
// until release is closed, when set.
type fakeExec struct {
	release chan struct{}

	mu    sync.Mutex
	runs  []string
	ended []error
}

func (e *fakeExec) Tools() []upstream.Tool {
	return []upstream.Tool{{Name: "exec__web1", Description: "Run on web1.", InputSchema: objectSchema, Tags: []string{"web1"}}}
}

func (e *fakeExec) Prepare(_ context.Context, _ access.Subject, _ string, args json.RawMessage) (Prepared, error) {
	if strings.Contains(string(args), "unreadable") {
		return Prepared{}, errors.New("script could not be read")
	}
	return Prepared{Args: args, Attached: "the script"}, nil
}

func (e *fakeExec) Run(ctx context.Context, who access.Subject, tool string, p Prepared) (*mcp.CallToolResult, error) {
	args := p.Args
	e.mu.Lock()
	e.runs = append(e.runs, who.String()+" "+tool+" "+string(args))
	e.mu.Unlock()
	if e.release != nil {
		select {
		case <-e.release:
		case <-ctx.Done():
			e.mu.Lock()
			e.ended = append(e.ended, ctx.Err())
			e.mu.Unlock()
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "canceled"}}}, nil
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ran " + string(args)}}}, nil
}

func (e *fakeExec) made() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.runs...)
}

var bossWeb1 = access.Grant{Subject: access.Agent("boss"), Kind: access.ResourceTool, Tag: "web1"}

func execServer(t *testing.T, e Exec, grants access.Grants, g Gate) (*Server, string) {
	t.Helper()
	s := New(sampleOps, staticResolver{"a": access.Agent("boss"), "b": access.Agent("other"), "op": access.Operator},
		WithAuthorizer(access.Matrix{Grants: grants}), WithExec(e), WithGate(g))
	mux := http.NewServeMux()
	mux.Handle("/mcp", s.Handler())
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return s, ts.URL + "/mcp"
}

func TestAnExecToolIsOfferedOnlyWhereAccessReachesItsTag(t *testing.T) {
	_, url := execServer(t, &fakeExec{}, grantList{bossWeb1}, &lockedGate{allow: true})
	assert.Contains(t, listed(t, connect(t, url, "a")), "exec__web1")
	assert.NotContains(t, listed(t, connect(t, url, "b")), "exec__web1")
	assert.NotContains(t, listed(t, connect(t, url, "op")), "exec__web1", "the operator too needs the tag")
}

func TestAnExecCallIsJudgedByTheGateThenRun(t *testing.T) {
	e := &fakeExec{}
	g := &lockedGate{allow: true}
	_, url := execServer(t, e, grantList{bossWeb1}, g)
	failed, text := toolText(t, connect(t, url, "a"), "exec__web1", map[string]any{"q": "uptime"})
	assert.False(t, failed, text)
	assert.Equal(t, `ran {"q":"uptime"}`, text)
	require.Len(t, g.questions(), 1)
	assert.Equal(t, "pao.exec__web1", g.questions()[0].Tool, "judged as pao's action, which the gate decides by the grant")
	assert.Equal(t, "the script", g.questions()[0].Attached, "what it carries is shown with it")
	assert.Equal(t, []string{`agent:boss exec__web1 {"q":"uptime"}`}, e.made())

	g.allow = false
	failed, text = toolText(t, connect(t, url, "a"), "exec__web1", map[string]any{"q": "reboot"})
	assert.True(t, failed)
	assert.Contains(t, text, "denied")
	assert.Len(t, e.made(), 1, "a denied call is never run")

	_, err := connect(t, url, "b").CallTool(context.Background(), &mcp.CallToolParams{Name: "exec__web1", Arguments: map[string]any{"q": "x"}})
	assert.Error(t, err, "out of reach: as a tool that does not exist")
	assert.Len(t, e.made(), 1)
}

func TestARunIsEndedWhenItsCallerGoes(t *testing.T) {
	e := &fakeExec{release: make(chan struct{})}
	s, url := execServer(t, e, grantList{bossWeb1}, &lockedGate{allow: true})
	cs := connect(t, url, "a")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "exec__web1", Arguments: map[string]any{"q": "sleep"}})
	}()
	require.Eventually(t, func() bool { return len(e.made()) == 1 }, 5*time.Second, 10*time.Millisecond)

	s.Forget(access.Agent("other"))
	time.Sleep(50 * time.Millisecond)
	e.mu.Lock()
	assert.Empty(t, e.ended, "another subject going ends nothing of boss's")
	e.mu.Unlock()

	s.Forget(access.Agent("boss"))
	require.Eventually(t, func() bool { e.mu.Lock(); defer e.mu.Unlock(); return len(e.ended) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.ErrorIs(t, e.ended[0], context.Canceled)
	<-done
	s.runsMu.Lock()
	assert.Empty(t, s.runs, "nothing left tracked")
	s.runsMu.Unlock()
}

func TestAnExecCallWhoseScriptCannotBeReadIsNeitherAskedNorRun(t *testing.T) {
	e := &fakeExec{}
	g := &lockedGate{allow: true}
	_, url := execServer(t, e, grantList{bossWeb1}, g)
	failed, text := toolText(t, connect(t, url, "a"), "exec__web1", map[string]any{"q": "unreadable"})
	assert.True(t, failed)
	assert.Contains(t, text, "script could not be read")
	assert.Empty(t, g.questions())
	assert.Empty(t, e.made())
}

// slowExec ends a canceled run only after keeping its output a moment later.
type slowExec struct {
	fakeExec
	kept chan struct{}
}

func (e *slowExec) Run(ctx context.Context, who access.Subject, tool string, p Prepared) (*mcp.CallToolResult, error) {
	<-ctx.Done()
	time.Sleep(100 * time.Millisecond)
	close(e.kept)
	return &mcp.CallToolResult{}, nil
}

func TestEndRunsWaitsUntilEachRunHasKeptWhatItMade(t *testing.T) {
	e := &slowExec{kept: make(chan struct{})}
	s, url := execServer(t, e, grantList{bossWeb1}, &lockedGate{allow: true})
	cs := connect(t, url, "a")
	go func() {
		_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "exec__web1", Arguments: map[string]any{"q": "x"}})
	}()
	require.Eventually(t, func() bool { s.runsMu.Lock(); defer s.runsMu.Unlock(); return len(s.runs) == 1 }, 5*time.Second, 10*time.Millisecond)

	s.EndRuns(context.Background(), access.Agent("boss"))
	select {
	case <-e.kept:
	default:
		t.Fatal("EndRuns returned before the run kept its output")
	}
	s.runsMu.Lock()
	assert.Empty(t, s.running, "nothing left to wait on")
	s.runsMu.Unlock()

	s.EndRuns(context.Background(), access.Agent("nobody"))
}

func TestEndRunsWaitsNoLongerThanItsContext(t *testing.T) {
	stuck := &stuckExec{}
	s, url := execServer(t, stuck, grantList{bossWeb1}, &lockedGate{allow: true})
	cs := connect(t, url, "a")
	go func() {
		_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "exec__web1", Arguments: map[string]any{"q": "x"}})
	}()
	require.Eventually(t, func() bool { s.runsMu.Lock(); defer s.runsMu.Unlock(); return len(s.runs) == 1 }, 5*time.Second, 10*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	s.EndRuns(ctx, access.Agent("boss"))
	assert.Less(t, time.Since(start), 2*time.Second)
	close(stuck.release())
}

// stuckExec ignores its context until released.
type stuckExec struct {
	fakeExec
	mu sync.Mutex
	ch chan struct{}
}

func (e *stuckExec) release() chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ch == nil {
		e.ch = make(chan struct{})
	}
	return e.ch
}

func (e *stuckExec) Run(context.Context, access.Subject, string, Prepared) (*mcp.CallToolResult, error) {
	<-e.release()
	return &mcp.CallToolResult{}, nil
}
