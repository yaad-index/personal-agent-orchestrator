package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

func rememberedPolicy(t *testing.T) *gate.Policy {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	b, err := json.Marshal([]gate.Rule{
		{Tool: "pao.home__TurnOff", Match: "(?i)fridge", Effect: gate.EffectDeny, Source: "config"},
		{Tool: "pao.books__search", Match: `^\{"q":"a\.b"\}$`, Effect: gate.EffectAllow, Source: gate.SourceOperator},
		{Tool: action.ShellTool, Command: &action.Command{Binary: "uname", Args: []string{"-s"}}, Effect: gate.EffectAllow, Source: gate.SourceOperator},
		{Tool: action.ShellTool, Command: &action.Command{Binary: "make"}, Scope: gate.ScopeAny, Effect: gate.EffectAllow, Source: gate.SourceOperator},
		{Tool: action.ShellTool, Command: &action.Command{Binary: "make"}, Effect: gate.EffectAllow, Source: gate.SourceOperator},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, b, 0o600))
	p, err := gate.LoadPolicy(path)
	require.NoError(t, err)
	return p
}

func TestRememberedApprovalsAreListedAndTakenBackWithTheOperatorsTokenAlone(t *testing.T) {
	p := rememberedPolicy(t)
	_, ts := newServer(t, &fakeLayer{}, WithRemembered(p))
	for _, auth := range []string{"", "Bearer wrong"} {
		resp := do(t, ts, http.MethodGet, "/v1/policy/remembered", "", auth)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, auth)
		resp = do(t, ts, http.MethodDelete, "/v1/policy/remembered?tool=pao.books__search&match="+url.QueryEscape(`^\{"q":"a\.b"\}$`), "", auth)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, auth)
	}
	require.Len(t, p.Remembered(), 4, "nothing was taken back without the token")

	c := &client.Client{URL: ts.URL, Token: token}
	list, err := c.Remembered(context.Background())
	require.NoError(t, err)
	require.Len(t, list.Rules, 4, "the deny from the configuration is not an approval")
	assert.Equal(t, apitypes.RememberedJSON{Tool: "pao.books__search", Match: `^\{"q":"a\.b"\}$`, Input: `{"q":"a.b"}`}, list.Rules[0])
	require.NotNil(t, list.Rules[1].Command)
	assert.Equal(t, "uname", list.Rules[1].Command.Binary)
	assert.Equal(t, "any", list.Rules[2].Scope, "a scoped approval is listed with its scope")
	assert.Empty(t, list.Rules[3].Scope)

	// the same command remembered exactly and for any arguments is two
	// approvals, each taken back on its own
	got, err := c.Forget(context.Background(), action.ShellTool, "", &action.Command{Binary: "make"}, "any")
	require.NoError(t, err)
	assert.True(t, got.Changed)
	require.Len(t, p.Remembered(), 3)
	assert.Equal(t, gate.ScopeExact, p.Remembered()[2].Scope, "the exact one stays")
	list, err = c.Remembered(context.Background())
	require.NoError(t, err)

	for _, r := range list.Rules {
		got, err := c.Forget(context.Background(), r.Tool, r.Match, r.Command, r.Scope)
		require.NoError(t, err)
		assert.True(t, got.Changed, r.Tool)
	}
	assert.Empty(t, p.Remembered())
	_, denied := p.Denies("pao.home__TurnOff", `{"name":"fridge"}`)
	assert.True(t, denied, "the deny stays")

	got, err = c.Forget(context.Background(), "pao.books__search", `^\{"q":"a\.b"\}$`, nil, "")
	require.NoError(t, err)
	assert.False(t, got.Changed, "taking back what is gone changes nothing")
}

func TestTheDenyFromTheConfigurationIsNotTakenBack(t *testing.T) {
	p := rememberedPolicy(t)
	_, ts := newServer(t, &fakeLayer{}, WithRemembered(p))
	c := &client.Client{URL: ts.URL, Token: token}

	got, err := c.Forget(context.Background(), "pao.home__TurnOff", "(?i)fridge", nil, "")

	require.NoError(t, err)
	assert.False(t, got.Changed)
	_, denied := p.Denies("pao.home__TurnOff", `{"name":"fridge"}`)
	assert.True(t, denied)
}

func TestTakingBackAnApprovalNamesItWhole(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithRemembered(rememberedPolicy(t)))
	for name, q := range map[string]string{
		"no tool":           "match=x",
		"neither":           "tool=Bash",
		"both":              "tool=Bash&match=x&command=" + url.QueryEscape(`{"binary":"uname"}`),
		"bad command":       "tool=Bash&command=" + url.QueryEscape(`{"binary":"uname","shell":"x"}`),
		"not JSON":          "tool=Bash&command=uname",
		"bad scope":         "tool=Bash&scope=binary&command=" + url.QueryEscape(`{"binary":"uname"}`),
		"scope, no command": "tool=x&match=y&scope=any",
	} {
		resp := do(t, ts, http.MethodDelete, "/v1/policy/remembered?"+q, "", "Bearer "+token)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, name)
	}
}

func TestLiteralInputIsTheOneInputAMatchAllows(t *testing.T) {
	for match, want := range map[string]string{
		`^\{"q":"a\.b"\}$`:  `{"q":"a.b"}`,
		`^` + "plain" + `$`: "plain",
		`^\{"q":"a.b"\}$`:   "",
		`(?i)fridge`:        "",
		`^(?i)fridge$`:      "",
		`^fridge`:           "",
		`fridge$`:           "",
		`^$`:                "",
		`^a|b$`:             "",
	} {
		assert.Equal(t, want, literalInput(match), match)
	}
}

func TestEveryDenyAndAskIsListed(t *testing.T) {
	p := rememberedPolicy(t)
	_, ts := newServer(t, &fakeLayer{}, WithFences(p))
	for _, auth := range []string{"", "Bearer wrong"} {
		resp := do(t, ts, http.MethodGet, "/v1/policy/rules", "", auth)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, auth)
	}
	list, err := (&client.Client{URL: ts.URL, Token: token}).Fences(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []apitypes.FenceJSON{
		{Tool: "pao.home__TurnOff", Match: "(?i)fridge", Effect: "deny"},
	}, list.Rules, "the policy file's deny; the approvals are not fences")
}

func TestAFenceMatchingOneInputSaysWhichInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	require.NoError(t, os.WriteFile(path, []byte(`[{"tool":"pao.home__TurnOff","match":"^\\{\"name\":\"fridge\"\\}$","effect":"deny"}]`), 0o600))
	p, err := gate.LoadPolicy(path)
	require.NoError(t, err)
	_, ts := newServer(t, &fakeLayer{}, WithFences(p))
	list, err := (&client.Client{URL: ts.URL, Token: token}).Fences(context.Background())
	require.NoError(t, err)
	require.Len(t, list.Rules, 1)
	assert.Equal(t, `{"name":"fridge"}`, list.Rules[0].Input)
}

func TestWithoutAPolicyThereIsNoRulesRoute(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{})
	resp := do(t, ts, http.MethodGet, "/v1/policy/rules", "", "Bearer "+token)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestAnApprovalIsRememberedAsAnAlwaysAnswerWould(t *testing.T) {
	p, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"))
	require.NoError(t, err)
	_, ts := newServer(t, &fakeLayer{}, WithRemembered(p))
	resp := do(t, ts, http.MethodPost, "/v1/policy/remembered", `{"tool":"pao.books__search","input":{"q":"a.b"}}`, "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Empty(t, p.Remembered())

	c := &client.Client{URL: ts.URL, Token: token}
	require.NoError(t, c.Remember(context.Background(), apitypes.RememberJSON{Tool: "pao.books__search", Input: json.RawMessage(`{ "z":1, "q":"a.b" }`)}))
	require.NoError(t, c.Remember(context.Background(), apitypes.RememberJSON{Tool: action.ShellTool, Command: &action.Command{Binary: "make"}, Scope: "any"}))
	list, err := c.Remembered(context.Background())
	require.NoError(t, err)
	require.Len(t, list.Rules, 2)
	assert.Equal(t, `{"q":"a.b","z":1}`, list.Rules[0].Input, "the input is remembered in its canonical form")
	assert.Equal(t, "any", list.Rules[1].Scope)
	rule, ok := p.Lookup("pao.books__search", `{"q":"a.b","z":1}`)
	require.True(t, ok)
	assert.Equal(t, gate.EffectAllow, rule.Effect)

	for name, body := range map[string]string{
		"no tool":            `{"input":{}}`,
		"neither":            `{"tool":"x"}`,
		"both":               `{"tool":"Bash","input":{},"command":{"binary":"uname"}}`,
		"scope, no command":  `{"tool":"x","input":{},"scope":"any"}`,
		"bad scope":          `{"tool":"Bash","command":{"binary":"uname"},"scope":"binary"}`,
		"not a command tool": `{"tool":"pao.books__search","command":{"binary":"uname"}}`,
		"a pattern":          `{"tool":"x","match":".*"}`,
	} {
		resp := do(t, ts, http.MethodPost, "/v1/policy/remembered", body, "Bearer "+token)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, name)
	}
	assert.Len(t, p.Remembered(), 2)
}
