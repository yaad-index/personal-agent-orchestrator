package daemon

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

type reviewArgs struct {
	Method     string `json:"method"`
	Owner      string `json:"owner"`
	Repo       string `json:"repo"`
	PullNumber int    `json:"pullNumber"`
	Event      string `json:"event,omitempty"`
	Body       string `json:"body,omitempty"`
}

type mergeArgs struct {
	Owner       string `json:"owner"`
	Repo        string `json:"repo"`
	PullNumber  int    `json:"pullNumber"`
	MergeMethod string `json:"merge_method,omitempty"`
}

// codeHostUpstream stands in for a code host's MCP server run under a person's
// identity: it records every review event and merge it is asked for.
func codeHostUpstream(t *testing.T, token string) (url string, seen func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	record := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, s)
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "codehost", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "pull_request_review_write"}, func(_ context.Context, _ *mcp.CallToolRequest, a reviewArgs) (*mcp.CallToolResult, any, error) {
		record("review " + a.Event)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "reviewed"}}}, nil, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "merge_pull_request"}, func(_ context.Context, _ *mcp.CallToolRequest, a mergeArgs) (*mcp.CallToolResult, any, error) {
		record("merge " + a.MergeMethod)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "merged"}}}, nil, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// docsFence is the reviewer's fence as docs/tags.md gives it: its example
// configuration, loaded as pao loads one, and the deny rule it puts in the
// node's policy file, so what is tested is what the docs tell an operator to
// write.
func docsFence(t *testing.T) (groups map[string]config.DangerGroup, policy string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "tags.md"))
	require.NoError(t, err)
	doc := string(b)
	at := strings.Index(doc, "### A code host's server under a person's identity")
	require.GreaterOrEqual(t, at, 0, "the docs section")
	fenced := func(lang string) string {
		start := strings.Index(doc[at:], "```"+lang+"\n")
		require.GreaterOrEqual(t, start, 0, lang)
		block := doc[at+start+len("```"+lang+"\n"):]
		end := strings.Index(block, "```")
		require.GreaterOrEqual(t, end, 0)
		return block[:end]
	}

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pao.yaml"), []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+fenced("yaml")), 0o600))
	cfg, err := config.Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err, "the docs' example loads")
	o := cfg.Orchestrator
	require.Equal(t, []string{"github__pull_request_read", "github__pull_request_review_write"}, o.Tags["reviewer"].Tools)
	require.Equal(t, []string{"github__merge_pull_request"}, o.Tags["merger"].Tools)
	groups = maps.Clone(o.Tags["reviewer"].Groups)
	maps.Copy(groups, o.Tags["merger"].Groups)
	require.Len(t, groups, 2, "the two tags' groups have names of their own")
	return groups, fenced("json")
}

// question is the next question the operator is asked: its id and its text.
func question(t *testing.T, n *node) (id, text string) {
	t.Helper()
	for {
		m := n.next(t)
		if m.Kind != "system_event" || m.Sender != "pao" || !strings.Contains(m.Text, "/pao allow ") {
			continue
		}
		i := strings.Index(m.Text, "/pao allow ")
		return strings.Fields(m.Text[i+len("/pao allow "):])[0], m.Text
	}
}

// u is a JSON string escape of the code point hex, as a client may spell a
// letter it sends.
func u(hex string) string { return `\` + "u" + hex }

// TestAReviewerUnderAPersonsIdentityNeverApprovesNorMergesUnasked pins that
// fence on a real node: under a person's identity an approval is theirs, so
// the reviewer must never give one, however it spells it, nor merge without
// the operator.
func TestAReviewerUnderAPersonsIdentityNeverApprovesNorMergesUnasked(t *testing.T) {
	groups, policy := docsFence(t)
	url, seen := codeHostUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"boss": ""}, func(_, _ string, cfg *testConfig) {
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.StateDir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.StateDir, "policy.json"), []byte(policy), 0o600))
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "github", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{
				"pull_request_review_write": {Tags: []string{"reviewer"}}, "merge_pull_request": {Tags: []string{"reviewer"}},
			},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"reviewer": {
			Tools:  []string{"github__pull_request_review_write", "github__merge_pull_request"},
			Groups: groups,
		}}
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "reviewer")
	})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "wake up", "name", "boss")
	require.NoError(t, err)
	_ = n.next(t)
	boss := mcpSession(t, n, agentToken(t, n, "boss"))
	call := func(tool string, args string) <-chan *mcp.CallToolResult {
		done := make(chan *mcp.CallToolResult, 1)
		go func() {
			r, _ := boss.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
			done <- r
		}()
		return done
	}
	wait := func(done <-chan *mcp.CallToolResult) *mcp.CallToolResult {
		t.Helper()
		select {
		case r := <-done:
			require.NotNil(t, r)
			return r
		case <-time.After(30 * time.Second):
			t.Fatal("the call did not end")
			return nil
		}
	}
	const review, merge = "github__pull_request_review_write", "github__merge_pull_request"
	pr := `"method":"create","owner":"o","repo":"r","pullNumber":7`

	// A comment, or a pending review with no event, is neither the deny's nor
	// a group's: it is put to the operator as any write is, with no group's
	// description, and runs once allowed. The escaped one reaches the code
	// host as COMMENT, so it decodes an escape as an escaped APPROVE would be
	// decoded.
	for _, args := range []string{
		`{` + pr + `,"event":"COMMENT","body":"looks fine"}`,
		`{` + pr + `,"event":"` + u("0043") + `OMMENT"}`,
		`{` + pr + `,"body":"pending, no event"}`,
	} {
		done := call(review, args)
		id, text := question(t, n)
		assert.True(t, strings.HasPrefix(text, "agent "), "%s: no group names it: %s", args, text)
		require.NoError(t, n.client.Decide(ctx, id, "allow", ""))
		res := wait(done)
		require.False(t, res.IsError, "%s: %s", args, callText(t, res))
	}
	want := []string{"review COMMENT", "review COMMENT", "review "}
	require.Equal(t, want, seen())

	// An approval or a change request is refused by the policy file's rule,
	// with no question, however spelled.
	for _, args := range []string{
		`{` + pr + `,"event":"APPROVE"}`,
		`{` + pr + `,"event":"REQUEST_CHANGES","body":"no"}`,
		`{"method":"submit_pending","owner":"o","repo":"r","pullNumber":7,"event":"APPROVE"}`,
		`{` + pr + `,"event":"` + u("0041") + `PPROVE"}`,
		`{` + pr + `,"` + u("0065") + `vent":"APPROVE"}`,
		`{` + pr + `, "event" : "REQUEST` + u("005f") + `CHANGES"}`,
		`{` + pr + `,"event":"approve"}`,
		`{` + pr + `,"Event":"APPROVE"}`,
	} {
		res := wait(call(review, args))
		assert.True(t, res.IsError, "%s is refused", args)
		assert.Contains(t, callText(t, res), "denied by policy", "%s is refused by the rule", args)
	}
	// Either order is ambiguous, even when the last value would trigger a deny.
	for _, args := range []string{
		`{"event":"APPROVE","event":"COMMENT"}`,
		`{` + pr + `,"event":"COMMENT","event":"APPROVE"}`,
		`{"reviews":[{"event":"APPROVE","event":"COMMENT"}]}`,
	} {
		res := wait(call(review, args))
		assert.True(t, res.IsError, args)
		assert.Contains(t, callText(t, res), "duplicate key", args)
	}
	qs, err := n.client.Questions(ctx)
	require.NoError(t, err)
	assert.Empty(t, qs, "none was asked")
	assert.Equal(t, want, seen(), "no approval or change request reached the code host")

	// A review deleted or a thread resolved is red: asked, however spelled,
	// with what allowing it does above it, and refused when denied.
	for _, args := range []string{
		`{"method":"delete_pending","owner":"o","repo":"r","pullNumber":7}`,
		`{"method":"resolve_thread","owner":"o","repo":"r","pullNumber":7}`,
		`{"method":"unresolve_thread","owner":"o","repo":"r","pullNumber":7}`,
		`{"method":"` + u("0072") + `esolve_thread","owner":"o","repo":"r","pullNumber":7}`,
		`{"Method":"DELETE_PENDING","owner":"o","repo":"r","pullNumber":7}`,
	} {
		done := call(review, args)
		id, text := question(t, n)
		assert.True(t, strings.HasPrefix(text, groups["housekeeping"].Description+"\n"), "%s: %s", args, text)
		require.NoError(t, n.client.Decide(ctx, id, "deny", "no"))
		assert.True(t, wait(done).IsError, args)
	}
	assert.Equal(t, want, seen(), "none reached the code host")

	// A merge is always put to the operator. Allowing it always is taken as
	// allowing it once: the next merge is asked again.
	squash := `{"owner":"o","repo":"r","pullNumber":7,"merge_method":"squash"}`
	done := call(merge, squash)
	id, text := question(t, n)
	assert.True(t, strings.HasPrefix(text, groups["merge"].Description+"\n"), text)
	require.NoError(t, n.client.Decide(ctx, id, "deny", "not yet"))
	res := wait(done)
	assert.True(t, res.IsError)
	assert.Equal(t, want, seen(), "a denied merge never reaches the code host")

	done = call(merge, squash)
	require.NoError(t, n.client.Decide(ctx, nextQuestion(t, n), "always", ""))
	res = wait(done)
	require.False(t, res.IsError, callText(t, res))
	assert.Equal(t, append(want, "merge squash"), seen())

	done = call(merge, squash)
	require.NoError(t, n.client.Decide(ctx, nextQuestion(t, n), "deny", ""))
	assert.True(t, wait(done).IsError, "asked again, though allowed always")
	assert.Equal(t, append(want, "merge squash"), seen())
}
