package daemon

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

type startupFleet struct{ noticeFleet }

func (*startupFleet) Candidates() []task.Candidate          { return nil }
func (*startupFleet) Headroom(string, core.BudgetRule) bool { return true }
func (*startupFleet) Admit(string, core.BudgetRule) core.BudgetAdmission {
	return core.BudgetAdmission{Allowed: true}
}

type startupWorker struct {
	task.OneOffs
	launched chan core.Profile
	ready    chan struct{}
}

func (*startupWorker) LaunchProfiles() []task.Profile { return []task.Profile{{Name: "writer"}} }
func (w *startupWorker) Spawn(_ context.Context, _ access.Subject, _, _, _, _ string, tags []string, starting func(string)) (core.Profile, error) {
	p := core.Profile{Name: "worker", Tags: tags}
	starting(p.Name)
	w.launched <- p
	<-w.ready
	return p, nil
}

func TestOneOffInjectsItsTaskSecretBeforeAssignment(t *testing.T) {
	reg := registry.New()
	svc := &task.Service{Store: &task.Store{Root: t.TempDir()}, Auth: access.Matrix{Grants: grantsOf{"operator": {{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "repo"}}}}}
	job, err := svc.Create(t.Context(), access.Operator, task.New{Profile: "writer", Title: "Review", Description: "Read the change", Done: "Reviewed", Tags: []string{"repo"}})
	require.NoError(t, err)
	fleet := &startupFleet{}
	d := task.NewDispatcher(svc, fleet, fleet)
	w := &startupWorker{launched: make(chan core.Profile, 1), ready: make(chan struct{})}
	d.OneOffs = w
	d.Pass(t.Context())
	defer d.Wait()
	ready := sync.OnceFunc(func() { close(w.ready) })
	defer ready()
	var p core.Profile
	select {
	case p = <-w.launched:
	case <-time.After(3 * time.Second):
		t.Fatal("worker never started", job.ID)
	}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{OneOff: true, Profile: "writer", Created: time.Now()}))
	assert.Empty(t, carriedTags(reg, svc.RunOf)(p.Name))

	addr, roots := egresstest.StartTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer real-value", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusNoContent)
	}))
	dir, err := testdir.New("eg")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(dir) }()
	var logs strings.Builder
	drv := &proxy.Driver{Dir: dir, Log: slog.New(slog.NewTextHandler(&logs, nil)), Carries: egressTags(reg, func() *task.Dispatcher { return d }), LookupNetIP: egresstest.LookupPublic, UpstreamRoots: roots, SystemBundle: os.DevNull,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		},
		Secrets: core.SecretResolverFunc(func(string) ([]byte, error) { return []byte("real-value"), nil })}
	eg, err := drv.Open(t.Context(), p.Name, core.EgressPolicy{Inject: []core.InjectRule{{Secret: "token", Env: "TOKEN", Hosts: []string{"a.test"}, Tags: []string{"repo"}}}})
	require.NoError(t, err)
	defer func() { assert.NoError(t, drv.Close(p.Name)) }()
	client, env := egresstest.Client(t, eg)
	request := func(status int) string {
		req, err := http.NewRequestWithContext(t.Context(), "GET", "https://a.test/", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+env["TOKEN"])
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, status, resp.StatusCode, string(body))
		return string(body)
	}
	request(http.StatusNoContent)
	ready()
	d.Wait()
	request(http.StatusNoContent)
	_, err = reg.SetTags(p.Name, nil)
	require.NoError(t, err)
	assert.Contains(t, request(http.StatusForbidden), "does not carry a tag")
	_, err = reg.SetTags(p.Name, p.Tags)
	require.NoError(t, err)
	_, paused, err := svc.PauseRun(job.ID, "repo")
	require.NoError(t, err)
	require.True(t, paused)
	assert.Contains(t, request(http.StatusForbidden), "no authorized launch or active agent run")
	assert.Contains(t, logs.String(), "refused a placeholder\" agent=worker run=")
}
