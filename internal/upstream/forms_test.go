package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

const formToken = "form-server-token-5f1e"

// formServer is an MCP server whose "remove" tool asks to be confirmed with a
// form that comes back as the call's own answer, as a provider's does.
type formServer struct {
	url string
	// enum is what the form offers; rounds is how many forms a call brings
	// before the server acts on the last answer.
	enum   []string
	rounds int
	// stall holds the server's answer to the call after the last form
	stall time.Duration

	mu      sync.Mutex
	answers []any // each answer the server got: the choice, or the action
}

func newFormServer(t *testing.T) *formServer {
	t.Helper()
	f := &formServer{enum: []string{"ALLOW_ONCE", "ALLOW_TOOL_ALWAYS", "DENY_ONCE"}, rounds: 1}
	srv := mcp.NewServer(&mcp.Implementation{Name: "forms", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "remove"}, func(_ context.Context, req *mcp.CallToolRequest, a args) (*mcp.CallToolResult, any, error) {
		asked := 0
		if req.Params.RequestState != "" {
			_ = json.Unmarshal([]byte(req.Params.RequestState), &asked)
		}
		if r, ok := req.Params.InputResponses["approval_choice"].(*mcp.ElicitResult); ok {
			f.mu.Lock()
			if r.Action == "accept" {
				f.answers = append(f.answers, r.Content["approval_choice"])
			} else {
				f.answers = append(f.answers, r.Action)
			}
			f.mu.Unlock()
			if asked >= f.rounds {
				time.Sleep(f.stall)
				if r.Action == "accept" && r.Content["approval_choice"] == "ALLOW_ONCE" {
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "removed " + a.Q}}}, nil, nil
				}
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "Action canceled."}}}, nil, nil
			}
		}
		state, _ := json.Marshal(asked + 1)
		return &mcp.CallToolResult{
			InputRequests: mcp.InputRequestMap{"approval_choice": &mcp.ElicitParams{
				Mode:    "form",
				Message: "**Standup** has 3 guests who will be told. key " + formToken,
				RequestedSchema: map[string]any{
					"type":     "object",
					"required": []string{"approval_choice"},
					"properties": map[string]any{"approval_choice": map[string]any{
						"type": "string", "title": "Allow pao to remove it?", "enum": f.enum, "enumNames": f.enum,
					}},
				},
			}},
			RequestState: string(state),
		}, nil, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+formToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	f.url = ts.URL
	return f
}

func (f *formServer) got() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]any(nil), f.answers...)
}

// operator answers forms as told, after wait, and keeps what it was shown.
type operator struct {
	allow bool
	wait  time.Duration

	mu    sync.Mutex
	shown []Form
}

func (o *operator) Confirm(_ context.Context, f Form) bool {
	o.mu.Lock()
	o.shown = append(o.shown, f)
	o.mu.Unlock()
	time.Sleep(o.wait)
	return o.allow
}

func (o *operator) asked() []Form {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]Form(nil), o.shown...)
}

func formsConf(url string) config.MCPUpstream {
	return config.MCPUpstream{Name: "cal", URL: url, Tools: map[string]config.UpstreamTool{"remove": {}},
		Forms: &config.UpstreamForms{Allow: "ALLOW_ONCE", Deny: "DENY_ONCE"}}
}

func newFormsUpstream(t *testing.T, cfg config.MCPUpstream, op Confirmer) *Server {
	t.Helper()
	s := New(cfg, fixed(formToken)).WithForms(op)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func remove(s *Server) (*mcp.CallToolResult, error) {
	return s.Call(WithAgent(context.Background(), "ana"), "remove", map[string]any{"q": "e1"})
}

func TestAFormTheOperatorAllowsIsAnsweredAllowOnceAndTheCallRuns(t *testing.T) {
	f := newFormServer(t)
	op := &operator{allow: true}
	res, err := remove(newFormsUpstream(t, formsConf(f.url), op))
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, "removed e1", res.Content[0].(*mcp.TextContent).Text)
	assert.Equal(t, []any{"ALLOW_ONCE"}, f.got(), "only the configured allow is ever sent, never a standing one")

	shown := op.asked()
	require.Len(t, shown, 1)
	assert.Equal(t, "ana", shown[0].Agent)
	assert.Equal(t, "cal", shown[0].Server)
	assert.Equal(t, "cal__remove", shown[0].Tool)
	assert.JSONEq(t, `{"q":"e1"}`, string(shown[0].Args))
	assert.Contains(t, shown[0].Message, "3 guests who will be told")
	assert.NotContains(t, shown[0].Message, formToken, "the server's message is scrubbed")
}

func TestAFormTheOperatorRefusesIsAnsweredDenyOnceAndTheCallIsRefused(t *testing.T) {
	f := newFormServer(t)
	res, err := remove(newFormsUpstream(t, formsConf(f.url), &operator{allow: false}))
	require.NoError(t, err)
	assert.True(t, res.IsError)
	assert.Equal(t, []any{"DENY_ONCE"}, f.got())
}

func TestAFormWithoutBothAnswersIsDeclinedUnasked(t *testing.T) {
	f := newFormServer(t)
	f.enum = []string{"ALLOW_ONCE", "ALLOW_TOOL_ALWAYS"}
	op := &operator{allow: true}
	res, err := remove(newFormsUpstream(t, formsConf(f.url), op))
	require.NoError(t, err)
	assert.True(t, res.IsError)
	assert.Equal(t, []any{"decline"}, f.got())
	assert.Empty(t, op.asked())
}

func TestAFormPastTheThirdOnOneCallIsDeclined(t *testing.T) {
	f := newFormServer(t)
	f.rounds = MaxFormRounds + 1
	op := &operator{allow: true}
	res, err := remove(newFormsUpstream(t, formsConf(f.url), op))
	require.NoError(t, err)
	assert.True(t, res.IsError)
	assert.Len(t, op.asked(), MaxFormRounds)
	assert.Equal(t, []any{"ALLOW_ONCE", "ALLOW_ONCE", "ALLOW_ONCE", "decline"}, f.got())
}

func TestTheCallsTimeLimitDoesNotRunOutWhileTheOperatorIsAsked(t *testing.T) {
	f := newFormServer(t)
	s := newFormsUpstream(t, formsConf(f.url), &operator{allow: true, wait: 600 * time.Millisecond})
	s.timeout = 300 * time.Millisecond
	res, err := remove(s)
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, []any{"ALLOW_ONCE"}, f.got())
}

func TestAServerNotConfiguredForFormsIsNeverAnsweredOne(t *testing.T) {
	f := newFormServer(t)
	cfg := formsConf(f.url)
	cfg.Forms = nil
	op := &operator{allow: true}
	_, err := remove(newFormsUpstream(t, cfg, op))
	require.Error(t, err)
	assert.Empty(t, op.asked())
	assert.Empty(t, f.got())
}

func TestAFormSentAsARequestOfItsOwnIsDeclined(t *testing.T) {
	op := &operator{allow: true}
	s := New(formsConf("https://forms.example/mcp"), nil).WithForms(op)
	ctx, cancel := s.begin(WithAgent(context.Background(), "ana"), "remove", json.RawMessage(`{}`))
	defer cancel()
	id, err := jsonrpc.MakeID(float64(7))
	require.NoError(t, err)
	res, err := s.elicit(ctx, &mcp.ElicitRequest{ID: id, Params: &mcp.ElicitParams{Message: "ok?", RequestedSchema: map[string]any{
		"type": "object", "properties": map[string]any{"c": map[string]any{"type": "string", "enum": []string{"ALLOW_ONCE", "DENY_ONCE"}}},
	}}})
	require.NoError(t, err)
	assert.Equal(t, "decline", res.Action)
	assert.Empty(t, op.asked())
}

func TestTheCallsWholeTimeLimitRunsAgainOnceTheOperatorAnswers(t *testing.T) {
	f := newFormServer(t)
	f.stall = 3 * time.Second
	s := newFormsUpstream(t, formsConf(f.url), &operator{allow: true})
	s.timeout = 300 * time.Millisecond
	start := time.Now()
	_, err := remove(s)
	require.Error(t, err, "the server is slower than the limit after the answer")
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestOnlyAFormWhoseOneFieldIsAChoiceOfBothAnswersIsAnswered(t *testing.T) {
	choice := map[string]any{"type": "string", "enum": []string{"ALLOW_ONCE", "DENY_ONCE"}}
	for name, c := range map[string]struct {
		schema any
		field  string
	}{
		"one choice":   {map[string]any{"type": "object", "properties": map[string]any{"pick": choice}}, "pick"},
		"two fields":   {map[string]any{"type": "object", "properties": map[string]any{"pick": choice, "note": map[string]any{"type": "string"}}}, ""},
		"not a string": {map[string]any{"type": "object", "properties": map[string]any{"pick": map[string]any{"type": "number", "enum": []string{"ALLOW_ONCE", "DENY_ONCE"}}}}, ""},
		"no fields":    {map[string]any{"type": "object"}, ""},
	} {
		field, ok := choiceField(c.schema, "ALLOW_ONCE", "DENY_ONCE")
		assert.Equal(t, c.field, field, name)
		assert.Equal(t, c.field != "", ok, name)
	}
}

func TestAFormThatSendsTheOperatorToAPageIsDeclined(t *testing.T) {
	op := &operator{allow: true}
	s := New(formsConf("https://forms.example/mcp"), nil).WithForms(op)
	ctx, cancel := s.begin(WithAgent(context.Background(), "ana"), "remove", json.RawMessage(`{}`))
	defer cancel()
	res, err := s.elicit(ctx, &mcp.ElicitRequest{Params: &mcp.ElicitParams{Mode: "url", Message: "go here", URL: "https://forms.example/ok",
		RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{"c": map[string]any{"type": "string", "enum": []string{"ALLOW_ONCE", "DENY_ONCE"}}}}}})
	require.NoError(t, err)
	assert.Equal(t, "decline", res.Action)
	assert.Empty(t, op.asked())
}
