package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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

// docsFence is the reviewer's fence as docs/running.md gives it: its example
// configuration, loaded as pao loads one, so the rules tested are the rules
// the docs tell an operator to write.
func docsFence(t *testing.T) []config.BundleRule {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "running.md"))
	require.NoError(t, err)
	doc := string(b)
	at := strings.Index(doc, "### A code host's server under a person's identity")
	require.GreaterOrEqual(t, at, 0, "the docs section")
	start := strings.Index(doc[at:], "```yaml\n")
	require.GreaterOrEqual(t, start, 0)
	block := doc[at+start+len("```yaml\n"):]
	end := strings.Index(block, "```")
	require.GreaterOrEqual(t, end, 0)
	block = block[:end]

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pao.yaml"), []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+block), 0o600))
	cfg, err := config.Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err, "the docs' example loads")
	o := cfg.Orchestrator
	require.Equal(t, []string{"github__pull_request_read", "github__pull_request_review_write"}, o.Tags["reviewer"].Tools)
	require.Equal(t, []string{"github__merge_pull_request"}, o.Tags["merger"].Tools)
	return append(slices.Clone(o.Tags["reviewer"].Policy), o.Tags["merger"].Policy...)
}

// u is a JSON string escape of the code point hex, as a client may spell a
// letter it sends.
func u(hex string) string { return `\` + "u" + hex }

// TestAReviewerUnderAPersonsIdentityNeverApprovesNorMergesUnasked pins that
// fence on a real node: under a person's identity an approval is theirs, so
// the reviewer must never give one, however it spells it, nor merge without
// the operator.
func TestAReviewerUnderAPersonsIdentityNeverApprovesNorMergesUnasked(t *testing.T) {
	fence := docsFence(t)
	url, seen := codeHostUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"boss": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "github", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{
				"pull_request_review_write": {Tags: []string{"reviewer"}}, "merge_pull_request": {Tags: []string{"reviewer"}},
			},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"reviewer": {
			Tools:  []string{"github__pull_request_review_write", "github__merge_pull_request"},
			Policy: fence,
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

	// A comment, or a pending review with no event, is not the fence's: it is
	// put to the operator as any write is, and runs once allowed. The escaped
	// one reaches the code host as COMMENT, so it decodes an escape as an
	// escaped APPROVE would be decoded.
	for _, args := range []string{
		`{` + pr + `,"event":"COMMENT","body":"looks fine"}`,
		`{` + pr + `,"event":"` + u("0043") + `OMMENT"}`,
		`{` + pr + `,"body":"pending, no event"}`,
	} {
		done := call(review, args)
		require.NoError(t, n.client.Decide(ctx, nextQuestion(t, n), "allow", ""))
		res := wait(done)
		require.False(t, res.IsError, "%s: %s", args, callText(t, res))
	}
	want := []string{"review COMMENT", "review COMMENT", "review "}
	require.Equal(t, want, seen())

	// An approval or a change request, and a review deleted or a thread
	// resolved, are refused by a rule, with no question, however spelled.
	for _, args := range []string{
		`{` + pr + `,"event":"APPROVE"}`,
		`{` + pr + `,"event":"REQUEST_CHANGES","body":"no"}`,
		`{"method":"submit_pending","owner":"o","repo":"r","pullNumber":7,"event":"APPROVE"}`,
		`{` + pr + `,"event":"` + u("0041") + `PPROVE"}`,
		`{` + pr + `,"` + u("0065") + `vent":"APPROVE"}`,
		`{` + pr + `, "event" : "REQUEST` + u("005f") + `CHANGES"}`,
		`{` + pr + `,"event":"approve"}`,
		`{` + pr + `,"Event":"APPROVE"}`,
		`{` + pr + `,"event":"COMMENT","event":"APPROVE"}`,
		`{"method":"delete_pending","owner":"o","repo":"r","pullNumber":7}`,
		`{"method":"resolve_thread","owner":"o","repo":"r","pullNumber":7}`,
		`{"method":"unresolve_thread","owner":"o","repo":"r","pullNumber":7}`,
		`{"method":"` + u("0072") + `esolve_thread","owner":"o","repo":"r","pullNumber":7}`,
		`{"Method":"DELETE_PENDING","owner":"o","repo":"r","pullNumber":7}`,
	} {
		res := wait(call(review, args))
		assert.True(t, res.IsError, "%s is refused", args)
		assert.Contains(t, callText(t, res), "denied by policy", "%s is refused by the rule", args)
	}
	qs, err := n.client.Questions(ctx)
	require.NoError(t, err)
	assert.Empty(t, qs, "none was asked")
	assert.Equal(t, want, seen(), "no approval or change request reached the code host")

	// A merge is always put to the operator. Allowing it always is taken as
	// allowing it once: the next merge is asked again.
	squash := `{"owner":"o","repo":"r","pullNumber":7,"merge_method":"squash"}`
	done := call(merge, squash)
	require.NoError(t, n.client.Decide(ctx, nextQuestion(t, n), "deny", "not yet"))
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
