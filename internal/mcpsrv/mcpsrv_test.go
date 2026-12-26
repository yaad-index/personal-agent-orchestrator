package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// fakeOps records who each operation was called as, and what with.
type fakeOps struct {
	agents   []AgentInfo
	profiles []LaunchProfileInfo
	err      error

	spawnName string
	spawnErr  error
	kill      KillInfo
	killErr   error
	harvests  []HarvestInfo
	harvest   HarvestInfo
	file      []byte
	opErr     error
	sent      []Delivered
	sendErr   error

	calls *[]opCall
}

type opCall struct {
	op   string
	who  access.Subject
	args []string
}

func (f fakeOps) rec(op string, who access.Subject, args ...string) {
	if f.calls != nil {
		*f.calls = append(*f.calls, opCall{op, who, args})
	}
}

func (f fakeOps) Agents() []AgentInfo { return f.agents }
func (f fakeOps) LaunchProfiles() ([]LaunchProfileInfo, error) {
	return f.profiles, f.err
}
func (f fakeOps) Spawn(_ context.Context, who access.Subject, profile, name, channel string, tags []string, seed string) (string, error) {
	args := []string{profile, name, channel}
	if len(tags) > 0 {
		args = append(args, "tags="+strings.Join(tags, ","))
	}
	if seed != "" {
		args = append(args, "seed="+seed)
	}
	f.rec("spawn", who, args...)
	return f.spawnName, f.spawnErr
}
func (f fakeOps) Kill(_ context.Context, who access.Subject, name string, endOnly bool) (KillInfo, error) {
	if endOnly {
		f.rec("kill", who, name, "end_only")
		return f.kill, f.killErr
	}
	f.rec("kill", who, name)
	return f.kill, f.killErr
}
func (f fakeOps) Harvests(who access.Subject) ([]HarvestInfo, error) {
	f.rec("harvests", who)
	return f.harvests, f.opErr
}
func (f fakeOps) Harvest(who access.Subject, id string) (HarvestInfo, error) {
	f.rec("harvest", who, id)
	return f.harvest, f.opErr
}

func (f fakeOps) Send(_ context.Context, who access.Subject, byTag bool, target, text string, approve func() error) ([]Delivered, error) {
	kind := "name"
	if byTag {
		kind = "tag"
	}
	if err := approve(); err != nil {
		return nil, err
	}
	f.rec("send", who, kind, target, text)
	return f.sent, f.sendErr
}
func (f fakeOps) HarvestFile(who access.Subject, id, path string) ([]byte, error) {
	f.rec("file", who, id, path)
	return f.file, f.opErr
}

var sampleOps = fakeOps{
	agents: []AgentInfo{
		{Name: "boss", Tags: []string{"lead"}, Backend: "harness", State: "running"},
		{Name: "tmp-a", Tags: []string{"temp", "research"}, Backend: "harness", State: "stopped", Temporary: true, Profile: "r", Channel: "local", Flag: "idle"},
	},
	profiles: []LaunchProfileInfo{{Name: "researcher", Description: "reads and reports"}},
}

// staticResolver maps tokens to subjects.
type staticResolver map[string]access.Subject

func (r staticResolver) Resolve(token string) (access.Subject, bool) {
	s, ok := r[token]
	return s, ok
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func serve(t *testing.T, ops Operations, res Resolver, opts ...Option) string {
	t.Helper()
	mux := http.NewServeMux()
	// A gate that allows, unless the test brings its own: what is under test
	// elsewhere is not the gate.
	mux.Handle("/mcp", New(ops, res, append([]Option{WithGate(recordingGate{allow: true, asked: &[]gate.Request{}})}, opts...)...).Handler())
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts.URL + "/mcp"
}

func connect(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: url, HTTPClient: &http.Client{Transport: bearer{token}}, DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func call[Out any](t *testing.T, cs *mcp.ClientSession, tool string) Out {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var out Out
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

type agentsOut struct {
	Agents []AgentInfo `json:"agents"`
}
type profilesOut struct {
	LaunchProfiles []LaunchProfileInfo `json:"profiles"`
}

func names(as []AgentInfo) []string {
	out := []string{}
	for _, a := range as {
		out = append(out, a.Name)
	}
	return out
}

func TestTheServerOffersItsTools(t *testing.T) {
	url := serve(t, sampleOps, NewOperatorResolver("tok"))
	cs := connect(t, url, "tok")
	res, err := cs.ListTools(context.Background(), nil)
	require.NoError(t, err)
	var got []string
	for _, tool := range res.Tools {
		got = append(got, tool.Name)
		switch tool.Name {
		case "spawn_agent", "kill_agent", "send_message":
			assert.False(t, tool.Annotations.ReadOnlyHint, tool.Name)
		default:
			assert.True(t, tool.Annotations.ReadOnlyHint, "%s only reads", tool.Name)
		}
		assert.NotEmpty(t, tool.Description)
	}
	assert.ElementsMatch(t, []string{"list_agents", "list_profiles", "spawn_agent", "kill_agent", "list_harvests", "read_harvest", "send_message"}, got)
}

func TestTheOperatorSeesEverything(t *testing.T) {
	url := serve(t, sampleOps, NewOperatorResolver("tok"))
	cs := connect(t, url, "tok")

	agents := call[agentsOut](t, cs, "list_agents")
	assert.Equal(t, []string{"boss", "tmp-a"}, names(agents.Agents))
	tmp := agents.Agents[1]
	assert.True(t, tmp.Temporary)
	assert.Equal(t, "idle", tmp.Flag)
	assert.Equal(t, "local", tmp.Channel)
	assert.Equal(t, []string{"temp", "research"}, tmp.Tags)

	profiles := call[profilesOut](t, cs, "list_profiles")
	assert.Equal(t, sampleOps.profiles, profiles.LaunchProfiles)
}

func TestARequestWithoutAKnownTokenNeverReachesAnyTool(t *testing.T) {
	url := serve(t, sampleOps, NewOperatorResolver("tok"))
	for _, auth := range []string{"", "Bearer wrong", "Bearer ", "tok", "Basic dG9rOnRvaw=="} {
		req, err := http.NewRequest("POST", url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_agents"}}`))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "auth %q", auth)
	}
}

func TestAnEmptyOperatorTokenResolvesNobody(t *testing.T) {
	_, ok := NewOperatorResolver("").Resolve("")
	assert.False(t, ok, "an unset token is not a credential that the empty string matches")
	_, ok = NewOperatorResolver("tok").Resolve("tok ")
	assert.False(t, ok)
	s, ok := NewOperatorResolver("tok").Resolve("tok")
	require.True(t, ok)
	assert.Equal(t, access.Operator, s)
}

func TestAnAgentSeesNothingByDefault(t *testing.T) {
	url := serve(t, sampleOps, staticResolver{"agent-tok": access.Agent("boss")})
	cs := connect(t, url, "agent-tok")

	assert.Empty(t, call[agentsOut](t, cs, "list_agents").Agents, "the default seam denies every agent, so none is listed: the same as a node with no agents")
	assert.Empty(t, call[profilesOut](t, cs, "list_profiles").LaunchProfiles)
}

// scopedReader lets one agent see agents carrying a tag, and the profiles.
type scopedReader struct{ agent, tag string }

func (r scopedReader) Allow(s access.Subject, a access.Action, res access.Resource) bool {
	if s.Kind == access.KindOperator {
		return true
	}
	if s.Kind != access.KindAgent || s.Name != r.agent {
		return false
	}
	switch a {
	case access.ListLaunchProfiles:
		return true
	case access.List:
		for _, tg := range res.Tags {
			if tg == r.tag {
				return true
			}
		}
	}
	return false
}

func TestAnAgentSeesExactlyWhatTheSeamAllowsIt(t *testing.T) {
	url := serve(t, sampleOps, staticResolver{"a": access.Agent("boss"), "b": access.Agent("other")},
		WithAuthorizer(scopedReader{agent: "boss", tag: "research"}))

	boss := connect(t, url, "a")
	assert.Equal(t, []string{"tmp-a"}, names(call[agentsOut](t, boss, "list_agents").Agents), "only the agent carrying the tag it may see")
	assert.Len(t, call[profilesOut](t, boss, "list_profiles").LaunchProfiles, 1)

	other := connect(t, url, "b")
	assert.Empty(t, call[agentsOut](t, other, "list_agents").Agents)
	assert.Empty(t, call[profilesOut](t, other, "list_profiles").LaunchProfiles)
}

func TestOneConnectionIsNeverTreatedAsAnotherSubject(t *testing.T) {
	url := serve(t, sampleOps, Chain{NewOperatorResolver("op"), staticResolver{"agent-tok": access.Agent("boss")}})
	op := connect(t, url, "op")
	ag := connect(t, url, "agent-tok")
	assert.Len(t, call[agentsOut](t, op, "list_agents").Agents, 2)
	assert.Empty(t, call[agentsOut](t, ag, "list_agents").Agents)
	assert.Len(t, call[agentsOut](t, op, "list_agents").Agents, 2, "and the agent's call did not change what the operator sees")
}

func TestAResolverThatReturnsNobodyIsRefused(t *testing.T) {
	url := serve(t, sampleOps, staticResolver{"zero": access.Subject{}})
	req, err := http.NewRequest("POST", url, strings.NewReader(`{}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer zero")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "a token that resolves to no subject is not accepted")
}

func TestAToolErrorIsReportedToTheCaller(t *testing.T) {
	ops := sampleOps
	ops.err = errors.New("profiles unreadable")
	cs := connect(t, serve(t, ops, NewOperatorResolver("tok")), "tok")
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_profiles"})
	require.NoError(t, err)
	assert.True(t, res.IsError)
}

func TestAnAgentThatLacksAnAuthorizerForLaunchProfilesGetsNoLaunchProfileError(t *testing.T) {
	ops := sampleOps
	ops.err = errors.New("profiles unreadable")
	cs := connect(t, serve(t, ops, staticResolver{"a": access.Agent("boss")}), "a")
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_profiles"})
	require.NoError(t, err)
	assert.False(t, res.IsError, "a denied caller is not told the profiles could not be read: the denial comes first")
}

func TestAnUnknownToolIsAProtocolError(t *testing.T) {
	cs := connect(t, serve(t, sampleOps, NewOperatorResolver("tok")), "tok")
	_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "no_such_tool"})
	require.Error(t, err)
}

func TestACallWithNoResolvedSubjectIsNobody(t *testing.T) {
	assert.Equal(t, access.Subject{}, subject(nil))
	assert.Equal(t, access.Subject{}, subject(&mcp.CallToolRequest{}))
	assert.Equal(t, access.Subject{}, subject(&mcp.CallToolRequest{Extra: &mcp.RequestExtra{}}))
	assert.False(t, access.Allowed(nil, subject(&mcp.CallToolRequest{}), access.List, access.Resource{}), "and nobody is denied, so a missing identity never opens anything")
}

func TestASessionIsRefusedToAnyoneButTheSubjectThatOpenedIt(t *testing.T) {
	agents := AgentResolver{Tokens: fakeTokens{"tok-a": "a", "tok-b": "b"}, Alive: func(string) bool { return true }}
	url := serve(t, sampleOps, Chain{NewOperatorResolver("tok"), agents})
	post := func(token, session, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest("POST", url, strings.NewReader(body))
		require.NoError(t, err)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		return resp
	}
	resp := post("tok-a", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	session := resp.Header.Get("Mcp-Session-Id")
	require.NotEmpty(t, session)

	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	assert.Equal(t, http.StatusForbidden, post("tok-b", session, list).StatusCode, "another agent cannot use it")
	assert.Equal(t, http.StatusForbidden, post("tok", session, list).StatusCode, "nor can the operator")
	assert.Equal(t, http.StatusUnauthorized, post("", session, list).StatusCode, "a session id is no credential")
	assert.Equal(t, http.StatusOK, post("tok-a", session, list).StatusCode, "its own subject can")
}

// toolText calls a tool and returns whether it failed, and its text.
func toolText(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) (bool, string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	require.NoError(t, err)
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	return res.IsError, text.String()
}

func structured[Out any](t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) Out {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var out Out
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func TestSpawnAndKillRunAsTheResolvedSubject(t *testing.T) {
	var calls []opCall
	ops := fakeOps{spawnName: "tmp-a", kill: KillInfo{HarvestID: "tmp-a-1", Complete: true, Files: 2, Bytes: 9, Summary: "harvested 2"}, calls: &calls}
	url := serve(t, ops, Chain{NewOperatorResolver("op"), staticResolver{"agent-tok": access.Agent("boss")}})
	op, ag := connect(t, url, "op"), connect(t, url, "agent-tok")

	out := structured[spawnOutput](t, op, "spawn_agent", map[string]any{"profile": "r", "name": "tmp-a", "channel": "local"})
	assert.Equal(t, "tmp-a", out.Name)
	k := structured[KillInfo](t, ag, "kill_agent", map[string]any{"name": "tmp-a"})
	assert.Equal(t, "tmp-a-1", k.HarvestID)
	assert.Equal(t, "harvested 2", k.Summary)
	_ = structured[KillInfo](t, ag, "kill_agent", map[string]any{"name": "cfg", "end_only": true})
	_ = structured[spawnOutput](t, ag, "spawn_agent", map[string]any{"profile": "r"})
	_ = structured[spawnOutput](t, ag, "spawn_agent", map[string]any{"profile": "r", "seed": "latest"})

	assert.Equal(t, []opCall{
		{"spawn", access.Operator, []string{"r", "tmp-a", "local"}},
		{"kill", access.Agent("boss"), []string{"tmp-a"}},
		{"kill", access.Agent("boss"), []string{"cfg", "end_only"}},
		{"spawn", access.Agent("boss"), []string{"r", "", ""}},
		{"spawn", access.Agent("boss"), []string{"r", "", "", "seed=latest"}},
	}, calls, "each call reaches the operation as the subject its connection resolved to: the surface decides nothing, the operation does")
}

func TestARefusedSpawnOrKillIsAToolErrorThatSaysWhatTheOperationSaid(t *testing.T) {
	ops := fakeOps{spawnErr: errors.New("request denied: no thanks"), killErr: errors.New("no such temporary agent")}
	cs := connect(t, serve(t, ops, NewOperatorResolver("tok")), "tok")

	failed, text := toolText(t, cs, "spawn_agent", map[string]any{"profile": "r"})
	assert.True(t, failed)
	assert.Contains(t, text, "no thanks", "a refusal by the gate reaches the caller with its reason")
	failed, text = toolText(t, cs, "kill_agent", map[string]any{"name": "x"})
	assert.True(t, failed)
	assert.Contains(t, text, "no such temporary agent")
}

func TestAnAgentThatIsNotReadyIsStillNamed(t *testing.T) {
	ops := fakeOps{spawnName: "tmp-a", spawnErr: errors.New("not ready")}
	cs := connect(t, serve(t, ops, NewOperatorResolver("tok")), "tok")
	failed, text := toolText(t, cs, "spawn_agent", map[string]any{"profile": "r"})
	assert.True(t, failed)
	assert.Contains(t, text, `"tmp-a"`, "the name is how the agent is found to be inspected or killed")
}

func TestToolsRefuseMissingRequiredArguments(t *testing.T) {
	var calls []opCall
	cs := connect(t, serve(t, fakeOps{calls: &calls}, NewOperatorResolver("tok")), "tok")
	for tool, args := range map[string]map[string]any{
		"spawn_agent":  {"profile": ""},
		"kill_agent":   {"name": ""},
		"read_harvest": {"id": ""},
	} {
		failed, _ := toolText(t, cs, tool, args)
		assert.True(t, failed, tool)
	}
	assert.Empty(t, calls, "an empty request never reaches the operation")
}

func TestHarvestListingAndReading(t *testing.T) {
	var calls []opCall
	ops := fakeOps{
		harvests: []HarvestInfo{{ID: "a-1", Agent: "a", Complete: true}},
		harvest:  HarvestInfo{ID: "a-1", Agent: "a", Files: []FileInfo{{Path: "x.txt", Size: 5}}},
		file:     []byte("hello"),
		calls:    &calls,
	}
	cs := connect(t, serve(t, ops, staticResolver{"a": access.Agent("boss")}), "a")

	list := structured[listHarvestsOutput](t, cs, "list_harvests", nil)
	require.Len(t, list.Harvests, 1)
	assert.Equal(t, "a-1", list.Harvests[0].ID)

	meta := structured[readHarvestOutput](t, cs, "read_harvest", map[string]any{"id": "a-1"})
	require.NotNil(t, meta.Harvest)
	assert.Equal(t, "x.txt", meta.Harvest.Files[0].Path)
	assert.Empty(t, meta.Content)

	body := structured[readHarvestOutput](t, cs, "read_harvest", map[string]any{"id": "a-1", "path": "x.txt"})
	assert.Equal(t, "utf8", body.Encoding)
	assert.Equal(t, "hello", body.Content)

	for _, c := range calls {
		assert.Equal(t, access.Agent("boss"), c.who, c.op)
	}
}

func TestBinaryAndOversizeHarvestFiles(t *testing.T) {
	ops := fakeOps{file: []byte{0xff, 0xfe, 0x00, 0x01}}
	cs := connect(t, serve(t, ops, NewOperatorResolver("tok")), "tok")
	out := structured[readHarvestOutput](t, cs, "read_harvest", map[string]any{"id": "a", "path": "bin"})
	assert.Equal(t, "base64", out.Encoding)
	assert.Equal(t, "//4AAQ==", out.Content)

	ops = fakeOps{file: make([]byte, maxFileBytes+1)}
	cs = connect(t, serve(t, ops, NewOperatorResolver("tok")), "tok")
	failed, text := toolText(t, cs, "read_harvest", map[string]any{"id": "a", "path": "big"})
	assert.True(t, failed)
	assert.Contains(t, text, "more than")

	ops = fakeOps{file: make([]byte, maxFileBytes)}
	cs = connect(t, serve(t, ops, NewOperatorResolver("tok")), "tok")
	_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "read_harvest", Arguments: map[string]any{"id": "a", "path": "edge"}})
	require.NoError(t, err, "exactly the limit is allowed")
}

func TestAnEmptyHarvestListIsAnArray(t *testing.T) {
	cs := connect(t, serve(t, fakeOps{}, NewOperatorResolver("tok")), "tok")
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_harvests"})
	require.NoError(t, err)
	raw, _ := json.Marshal(res.StructuredContent)
	assert.JSONEq(t, `{"harvests":[]}`, string(raw))
}

func TestAnOperationErrorOnReadIsAToolError(t *testing.T) {
	cs := connect(t, serve(t, fakeOps{opErr: errors.New("harvest not found")}, NewOperatorResolver("tok")), "tok")
	for tool, args := range map[string]map[string]any{
		"read_harvest": {"id": "x", "path": "p"},
	} {
		failed, text := toolText(t, cs, tool, args)
		assert.True(t, failed)
		assert.Contains(t, text, "harvest not found")
	}
	failed, _ := toolText(t, cs, "list_harvests", nil)
	assert.True(t, failed)
}

func TestSendMessageRunsAsTheResolvedSubjectAndNeverAsAnotherName(t *testing.T) {
	var calls []opCall
	ops := fakeOps{sent: []Delivered{{Agent: "tmp-a", Launched: true}}, calls: &calls}
	url := serve(t, ops, Chain{NewOperatorResolver("op"), staticResolver{"agent-tok": access.Agent("boss")}})
	op, ag := connect(t, url, "op"), connect(t, url, "agent-tok")

	out := structured[sendOutput](t, op, "send_message", map[string]any{"name": "tmp-a", "text": "hello"})
	require.Len(t, out.Delivered, 1)
	assert.True(t, out.Delivered[0].Launched)
	_ = structured[sendOutput](t, ag, "send_message", map[string]any{"tag": "team", "text": "all hands"})

	assert.Equal(t, []opCall{
		{"send", access.Operator, []string{"name", "tmp-a", "hello"}},
		{"send", access.Agent("boss"), []string{"tag", "team", "all hands"}},
	}, calls)

	// There is no way to say who the message is from: a caller that tries is refused.
	calls = nil
	res, err := ag.CallTool(context.Background(), &mcp.CallToolParams{Name: "send_message", Arguments: map[string]any{"name": "x", "text": "hi", "sender": "operator"}})
	if err == nil {
		assert.True(t, res.IsError, "an unknown argument is refused")
	}
	assert.Empty(t, calls, "and nothing was sent")
}

func TestSendMessageNeedsExactlyOneTargetAndSomeText(t *testing.T) {
	var calls []opCall
	cs := connect(t, serve(t, fakeOps{calls: &calls}, NewOperatorResolver("tok")), "tok")
	for _, args := range []map[string]any{
		{"text": "hi"},
		{"name": "a", "tag": "b", "text": "hi"},
		{"name": "a", "text": ""},
		{"name": "a"},
	} {
		failed, _ := toolText(t, cs, "send_message", args)
		assert.True(t, failed, "%v", args)
	}
	assert.Empty(t, calls, "nothing malformed reaches the operation")
}

func TestSendMessageReportsPerAgentOutcomesAndRefusals(t *testing.T) {
	ops := fakeOps{sent: []Delivered{{Agent: "a"}, {Agent: "b", Error: "paste failed"}}}
	cs := connect(t, serve(t, ops, NewOperatorResolver("tok")), "tok")
	out := structured[sendOutput](t, cs, "send_message", map[string]any{"tag": "team", "text": "hi"})
	assert.Equal(t, ops.sent, out.Delivered, "one agent failing is reported without hiding the other")

	ops = fakeOps{sendErr: errors.New("no agent matches: tag \"team\"")}
	cs = connect(t, serve(t, ops, NewOperatorResolver("tok")), "tok")
	failed, text := toolText(t, cs, "send_message", map[string]any{"tag": "team", "text": "hi"})
	assert.True(t, failed)
	assert.Contains(t, text, "no agent matches")
}

type fakeTokens map[string]string

func (f fakeTokens) Resolve(token string) (string, bool) {
	n, ok := f[token]
	return n, ok
}

func TestAnAgentTokenResolvesToTheAgentOnlyWhileItsSessionIsAlive(t *testing.T) {
	alive := map[string]bool{"a": true}
	r := AgentResolver{Tokens: fakeTokens{"tok-a": "a", "tok-b": "b"}, Alive: func(n string) bool { return alive[n] }}

	s, ok := r.Resolve("tok-a")
	require.True(t, ok)
	assert.Equal(t, access.Agent("a"), s)

	_, ok = r.Resolve("tok-b")
	assert.False(t, ok, "its session is gone: the token no longer identifies anyone")
	_, ok = r.Resolve("unknown")
	assert.False(t, ok)
	alive["a"] = false
	_, ok = r.Resolve("tok-a")
	assert.False(t, ok, "and it stops the moment the session does, with nothing revoked")
}

func TestAnAgentResolverWithNothingToCheckRefusesEverything(t *testing.T) {
	_, ok := AgentResolver{Tokens: fakeTokens{"t": "a"}}.Resolve("t")
	assert.False(t, ok, "no liveness check means no identity: liveness is part of it, not an option")
	_, ok = AgentResolver{Alive: func(string) bool { return true }}.Resolve("t")
	assert.False(t, ok)
	_, ok = AgentResolver{Tokens: fakeTokens{"t": ""}, Alive: func(string) bool { return true }}.Resolve("t")
	assert.False(t, ok, "a token that names no agent identifies nobody")
}

type grantList []access.Grant

func (l grantList) Of(s access.Subject) []access.Grant {
	var out []access.Grant
	for _, g := range l {
		if g.Subject == s {
			out = append(out, g)
		}
	}
	return out
}

func TestUnderTheMatrixAnAgentSeesTheLaunchProfilesWhoseTagsItMayReach(t *testing.T) {
	ops := sampleOps
	ops.profiles = []LaunchProfileInfo{
		{Name: "researcher", Description: "reads"},
		{Name: "deployer", Description: "ships"},
		{Name: "bare", Description: "no tags"},
	}
	m := access.Matrix{Grants: grantList{
		{Subject: access.Agent("boss"), Kind: access.ResourceAgent, Tag: "research"},
		{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "research"},
		{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "ops"},
	}}
	url := serve(t, ops, staticResolver{"a": access.Agent("boss"), "b": access.Agent("other"), "op": access.Operator}, WithAuthorizer(m))

	assert.Equal(t, ops.profiles, call[profilesOut](t, connect(t, url, "a"), "list_profiles").LaunchProfiles)
	assert.Empty(t, call[profilesOut](t, connect(t, url, "b"), "list_profiles").LaunchProfiles)
	assert.Len(t, call[profilesOut](t, connect(t, url, "op"), "list_profiles").LaunchProfiles, 3)

	ops.err = errors.New("profiles unreadable")
	url = serve(t, ops, staticResolver{"a": access.Agent("boss"), "op": access.Operator}, WithAuthorizer(m))
	res, err := connect(t, url, "a").CallTool(context.Background(), &mcp.CallToolParams{Name: "list_profiles"})
	require.NoError(t, err)
	assert.False(t, res.IsError, "an agent that reaches some profiles is still not told they could not be read")
	res, err = connect(t, url, "op").CallTool(context.Background(), &mcp.CallToolParams{Name: "list_profiles"})
	require.NoError(t, err)
	assert.True(t, res.IsError, "the operator is")
}

// allowAllSeam lets every subject reach everything, so what is under test is the
// gate alone.
type allowAllSeam struct{}

func (allowAllSeam) Allow(access.Subject, access.Action, access.Resource) bool { return true }

// recordingGate answers every question the same way and keeps what it was asked.
type recordingGate struct {
	allow bool
	asked *[]gate.Request
}

func (g recordingGate) Decide(_ context.Context, req gate.Request) gate.Decision {
	*g.asked = append(*g.asked, req)
	if g.allow {
		return gate.Decision{Allow: true}
	}
	return gate.Decision{Reason: "the operator said no"}
}

func (g recordingGate) Denied(string, json.RawMessage) (string, bool) { return "", false }

func TestEveryToolAnAgentCallsIsPaosActionAndJudgedOnPaosSide(t *testing.T) {
	ops := sampleOps
	ops.sent = []Delivered{{Agent: "tmp-a"}}
	asked := &[]gate.Request{}
	url := serve(t, ops, staticResolver{"a": access.Agent("boss"), "op": access.Operator},
		WithAuthorizer(allowAllSeam{}), WithGate(recordingGate{allow: true, asked: asked}))
	a := connect(t, url, "a")
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"list_agents", nil},
		{"list_profiles", nil},
		{"list_harvests", nil},
		{"read_harvest", map[string]any{"id": "h1"}},
		{"send_message", map[string]any{"name": "tmp-a", "text": "hi"}},
	} {
		res, err := a.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		require.NoError(t, err, c.tool)
		assert.False(t, res.IsError, c.tool)
	}
	var names []string
	for _, r := range *asked {
		names = append(names, r.Tool)
		assert.Equal(t, "boss", r.Agent, "the question says whom pao acts for")
	}
	assert.Equal(t, []string{ActionList, ActionListLaunchProfiles, ActionListHarvests, ActionReadHarvest, ActionRoute}, names, "one question per call")
	assert.JSONEq(t, `{"name":"tmp-a","text":"hi"}`, string((*asked)[4].Input), "with the call's own arguments")

	*asked = nil
	op := connect(t, url, "op")
	_, err := op.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_agents"})
	require.NoError(t, err)
	assert.Empty(t, *asked, "the operator's own call is not asked of the operator")
}

func TestADeniedActionIsNotTakenAndTheAgentIsToldSo(t *testing.T) {
	ops := sampleOps
	var calls []opCall
	ops.calls = &calls
	asked := &[]gate.Request{}
	url := serve(t, ops, staticResolver{"a": access.Agent("boss")}, WithAuthorizer(allowAllSeam{}), WithGate(recordingGate{asked: asked}))
	a := connect(t, url, "a")

	failed, msg := toolText(t, a, "send_message", map[string]any{"name": "tmp-a", "text": "hi"})
	assert.True(t, failed)
	assert.Contains(t, msg, "denied: the operator said no")
	assert.Empty(t, calls, "nothing was sent")

	for tool, args := range map[string]map[string]any{
		"list_agents":   nil,
		"list_profiles": nil,
		"list_harvests": nil,
		"read_harvest":  {"id": "h1"},
	} {
		failed, msg = toolText(t, a, tool, args)
		assert.True(t, failed, tool)
		assert.Contains(t, msg, "denied", tool)
		assert.NotContains(t, msg, "tmp-a", "and nothing was shown: %s", tool)
	}
	assert.Len(t, *asked, 5)
}

func TestWithoutAGateEveryAgentActionIsDenied(t *testing.T) {
	srv := New(sampleOps, staticResolver{}, WithAuthorizer(allowAllSeam{}))
	assert.ErrorIs(t, srv.approve(context.Background(), access.Agent("boss"), ActionList, nil), ErrDenied)
	assert.NoError(t, srv.approve(context.Background(), access.Operator, ActionList, nil))
	assert.ErrorIs(t, srv.approve(context.Background(), access.Subject{}, ActionList, nil), ErrDenied)
}

func TestTheGateRulesReadPaosReadsAsLowRiskAndLetTheAgentsCallsThrough(t *testing.T) {
	p, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"), GateRules("pao")...)
	require.NoError(t, err)
	g := &gate.Gate{Policy: p, AutoAllow: gate.DefaultAutoAllow()}
	for _, a := range []string{ActionList, ActionListLaunchProfiles, ActionListHarvests, ActionReadHarvest} {
		assert.True(t, g.Decide(context.Background(), gate.Request{Agent: "boss", Tool: a, Input: []byte("null")}).Allow, a)
	}
	for _, tool := range ToolNames {
		assert.True(t, g.Decide(context.Background(), gate.Request{Agent: "boss", Tool: "mcp__pao__" + tool, Input: []byte("{}")}).Allow, "the hook lets %s through", tool)
	}
	for _, a := range []string{ActionRoute, ActionSpawn, ActionKill, "mcp__other__send_message"} {
		d := g.Decide(context.Background(), gate.Request{Agent: "boss", Tool: a, Input: []byte("{}")})
		assert.False(t, d.Allow, "%s is not waved through: with no one to ask it is denied", a)
	}
}

func TestSpawnPassesExtraTags(t *testing.T) {
	var calls []opCall
	ops := fakeOps{spawnName: "tmp-a", calls: &calls}
	cs := connect(t, serve(t, ops, NewOperatorResolver("op")), "op")
	_ = structured[spawnOutput](t, cs, "spawn_agent", map[string]any{"profile": "r", "tags": []string{"night", "late"}})
	assert.Equal(t, []opCall{{"spawn", access.Operator, []string{"r", "", "", "tags=night,late"}}}, calls)
}

func TestForgettingASubjectClosesItsSessionsAndLeavesOthersAlone(t *testing.T) {
	agents := AgentResolver{Tokens: fakeTokens{"tok-a": "a", "tok-b": "b"}, Alive: func(string) bool { return true }}
	srv := New(sampleOps, agents)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	a := connect(t, ts.URL, "tok-a")
	b := connect(t, ts.URL, "tok-b")
	_, err := a.ListTools(context.Background(), nil)
	require.NoError(t, err)

	srv.Forget(access.Agent("a"))
	srv.mu.Lock()
	_, kept := srv.subjects[access.Agent("a")]
	_, keptB := srv.subjects[access.Agent("b")]
	srv.mu.Unlock()
	assert.False(t, kept, "nothing is kept for a")
	assert.True(t, keptB)
	_, err = a.ListTools(context.Background(), nil)
	assert.Error(t, err, "a's session is gone")
	_, err = b.ListTools(context.Background(), nil)
	assert.NoError(t, err, "b's is not")
	_, err = connect(t, ts.URL, "tok-a").ListTools(context.Background(), nil)
	assert.NoError(t, err, "a connects again on a new server")

	srv.Forget(access.Agent("nobody"))
}
