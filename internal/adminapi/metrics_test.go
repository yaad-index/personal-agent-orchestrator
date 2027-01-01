package adminapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webui"
)

// listTasks is a TasksAPI that only lists.
type listTasks struct {
	TasksAPI
	tasks []apitypes.TaskJSON
	err   error
}

func (l listTasks) List(context.Context, access.Subject) ([]apitypes.TaskJSON, error) {
	return l.tasks, l.err
}

func TestMetricsAreServedOnlyWhenWiredAndOnlyWithTheToken(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{})
	assert.Equal(t, http.StatusNotFound, do(t, ts, "GET", "/metrics", "", bearer()).StatusCode)

	_, ts = newServer(t, &fakeLayer{}, WithMetrics(func() []metrics.Family { return nil }))
	for _, auth := range []string{"", "Bearer wrong", token} {
		assert.Equal(t, http.StatusUnauthorized, do(t, ts, "GET", "/metrics", "", auth).StatusCode, auth)
	}
	resp := do(t, ts, "GET", "/metrics", "", bearer())
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, metrics.ContentType, resp.Header.Get("Content-Type"))
}

func TestMetricsAreReadFromTheStatePaoKeeps(t *testing.T) {
	node := apitypes.NodeJSON{Build: "v1.2.3", Agents: []apitypes.NodeAgentJSON{
		{Name: "a1", Profile: "dev", Backend: "claude", Flag: "active"},
		{Name: "a2", Profile: "dev", Backend: "claude", Flag: "active"},
		{Name: "a3", Profile: "ops", Backend: "codex", Flag: "stopped"},
	}}
	budget := []apitypes.BudgetJSON{
		{Account: "sub", State: "readable", Headroom: true, Week: &apitypes.BudgetWindowJSON{Left: 40}, FiveHour: &apitypes.BudgetWindowJSON{Left: 75}},
		{Account: "api", State: "fault", Fault: "secret must not show"},
	}
	tasks := []apitypes.TaskJSON{
		{Task: task.Task{ID: "t-a", Title: "never shown", Status: task.Open}, Folder: task.FolderOpen},
		{Task: task.Task{ID: "t-b", Status: task.Running}, Folder: task.FolderOpen, Stalled: true},
		{Task: task.Task{ID: "t-c", Status: task.Done}, Folder: task.FolderArchive},
		{Task: task.Task{ID: "t-d", Status: task.Done}, Folder: task.FolderArchive},
	}
	events := metrics.NewCounter("pao_test_events_total", "test", "kind")
	events.Inc("x")
	_, ts := newServer(t, &fakeLayer{},
		WithNode(func() apitypes.NodeJSON { return node }),
		WithBudget(func() []apitypes.BudgetJSON { return budget }),
		WithTasks(listTasks{tasks: tasks, err: errors.New("one broken file")}),
		WithMetrics(func() []metrics.Family { return []metrics.Family{events.Family()} }))

	resp := do(t, ts, "GET", "/metrics", "", bearer())
	require.Equal(t, http.StatusOK, resp.StatusCode)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	body := string(b)
	for _, line := range []string{
		`pao_build_info{version="v1.2.3"} 1`,
		`pao_agents{profile="dev",backend="claude",activity="active"} 2`,
		`pao_agents{profile="ops",backend="codex",activity="stopped"} 1`,
		`pao_tasks{folder="archive",status="done"} 2`,
		`pao_tasks{folder="open",status="open"} 1`,
		`pao_tasks{folder="open",status="running"} 1`,
		`pao_tasks_stalled 1`,
		`pao_budget_state{account="sub",state="readable"} 1`,
		`pao_budget_state{account="sub",state="fault"} 0`,
		`pao_budget_state{account="api",state="fault"} 1`,
		`pao_budget_headroom{account="sub"} 1`,
		`pao_budget_headroom{account="api"} 0`,
		`pao_budget_window_left_ratio{account="sub",window="week"} 0.4`,
		`pao_budget_window_left_ratio{account="sub",window="five_hour"} 0.75`,
		`pao_test_events_total{kind="x"} 1`,
	} {
		assert.Contains(t, body, line+"\n")
	}
	for _, secret := range []string{"never shown", "t-a", "a1", "secret must not show"} {
		assert.NotContains(t, body, secret, "no task, agent or reason text is exposed")
	}
}

const metricsToken = "metrics-only"

func TestTheMetricsTokenReadsMetricsAndNothingElse(t *testing.T) {
	sessions := webui.NewSessions(12*time.Hour, false)
	restarts := 0
	_, ts := newServer(t, &fakeLayer{},
		WithMetrics(func() []metrics.Family { return nil }),
		WithMetricsToken(metricsToken),
		WithNode(func() apitypes.NodeJSON { return apitypes.NodeJSON{Build: "b"} }),
		WithRestart(func() { restarts++ }),
		WithSessions(sessions), WithMount(webui.Prefix, webui.Handler(sessions, token)))
	scraper := "Bearer " + metricsToken

	assert.Equal(t, http.StatusOK, do(t, ts, "GET", "/metrics", "", scraper).StatusCode)
	assert.Equal(t, http.StatusOK, do(t, ts, "GET", "/metrics", "", bearer()).StatusCode, "the operator's token still reads it")

	assert.Equal(t, http.StatusUnauthorized, do(t, ts, "GET", "/v1/node", "", scraper).StatusCode, "a read route refuses it")
	assert.Equal(t, http.StatusUnauthorized, do(t, ts, "POST", "/v1/node/restart", "", scraper).StatusCode, "a write route refuses it")
	assert.Zero(t, restarts)
	assert.Equal(t, http.StatusUnauthorized,
		send(t, "POST", ts.URL+"/ui/api/login", `{"token":"`+metricsToken+`"}`, map[string]string{webauth.Header: "1"}, nil),
		"nor does it sign in to the UI")
}

func TestWithoutAMetricsTokenOnlyTheOperatorReadsMetrics(t *testing.T) {
	url, cookie := uiServer(t, &fakeLayer{}, WithMetrics(func() []metrics.Family { return nil }))
	assert.Equal(t, http.StatusOK, send(t, "GET", url+"/metrics", "", nil, cookie), "the UI session reads it")
	assert.Equal(t, http.StatusOK, send(t, "GET", url+"/metrics", "", map[string]string{"Authorization": bearer()}, nil))
	for _, auth := range []string{"", "Bearer ", "Bearer " + metricsToken} {
		assert.Equal(t, http.StatusUnauthorized, send(t, "GET", url+"/metrics", "", map[string]string{"Authorization": auth}, nil), auth)
	}
}
