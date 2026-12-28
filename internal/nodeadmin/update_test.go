package nodeadmin

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// withUpdate gives the fixture's service an update that records what it was
// asked to install, running "pao-v1.0.0" with "pao-v1.2.0" the latest release.
func withUpdate(t *testing.T, f *fixture) (asked *[]PendingUpdate, broken *error) {
	t.Helper()
	if update.Check("pao-v1.2.0") != nil {
		t.Skip("platform has no release binary")
	}
	_, broken = withRestart(t, f, newClock())
	asked = &[]PendingUpdate{}
	f.svc.UpdateNode = func(u PendingUpdate) error { *asked = append(*asked, u); return nil }
	f.svc.Version = "pao-v1.0.0"
	f.svc.LatestRelease = func(context.Context) (string, error) { return "pao-v1.2.0", nil }
	return asked, broken
}

func TestAnUpdateIsItsOwnGatedActNamingTheVersion(t *testing.T) {
	f := newFixture(t)
	asked, _ := withUpdate(t, f)
	out, err := f.svc.Update(context.Background(), access.Agent("admin"), " pao-v1.1.0 ")
	require.NoError(t, err)
	assert.Equal(t, "pao.node_admin.update_node", out.Action)
	require.Len(t, f.gate.reqs, 1)
	assert.Equal(t, "pao.node_admin.update_node", f.gate.reqs[0].Tool)
	assert.Equal(t, "admin", f.gate.reqs[0].Agent)
	assert.JSONEq(t, `{"kind":"update_node","tier":"node-admin","version":"pao-v1.1.0","running":"pao-v1.0.0"}`, string(f.gate.reqs[0].Input))
	require.Len(t, *asked, 1)
	assert.Equal(t, PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0", Action: "pao.node_admin.update_node", Answered: true, Detail: out.Detail}, (*asked)[0])
	assert.FileExists(t, f.svc.Restarts.Path, "an update counts as the restart it makes")
	assert.Contains(t, f.log.String(), "node act authorized")
	assert.NotContains(t, f.log.String(), "node act done", "allowed is not done")
}

func TestLatestIsResolvedBeforeTheGateSoTheGateShowsTheVersion(t *testing.T) {
	f := newFixture(t)
	asked, _ := withUpdate(t, f)
	_, err := f.svc.Update(context.Background(), access.Agent("admin"), "latest")
	require.NoError(t, err)
	require.Len(t, f.gate.reqs, 1)
	assert.JSONEq(t, `{"kind":"update_node","tier":"node-admin","version":"pao-v1.2.0","running":"pao-v1.0.0","asked_for":"latest"}`, string(f.gate.reqs[0].Input))
	assert.Equal(t, "pao-v1.2.0", (*asked)[0].Tag)
}

func TestAnUpdateNeedsANodeTagWhichNodeRootInherits(t *testing.T) {
	f := newFixture(t)
	asked, _ := withUpdate(t, f)
	ctx := context.Background()
	_, err := f.svc.Update(ctx, access.Agent("none"), "pao-v1.1.0")
	require.ErrorIs(t, err, ErrForbidden)
	_, err = f.svc.Update(ctx, access.Operator, "pao-v1.1.0")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Empty(t, f.gate.reqs)
	assert.Empty(t, *asked)

	out, err := f.svc.Update(ctx, access.Agent("root"), "pao-v1.1.0")
	require.NoError(t, err)
	assert.Equal(t, "pao.node_admin.update_node", out.Action, "node-root asks for it as the node-admin act it is")

	// A tag taken away while the gate was asked takes the update with it.
	f2 := newFixture(t)
	asked2, _ := withUpdate(t, f2)
	f2.gate.during = func() { f2.tags["admin"] = []string{"plain"} }
	_, err = f2.svc.Update(ctx, access.Agent("admin"), "pao-v1.1.0")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Empty(t, *asked2)
}

func TestAnUpdateIsRefusedBeforeTheGateWhenItCannotBeMade(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		target string
		set    func(f *fixture, broken *error)
		want   error
	}{
		{"no version", " ", nil, ErrInvalid},
		{"not a release tag", "v1.1.0", nil, ErrInvalid},
		{"the running version", "pao-v1.0.0", nil, ErrInvalid},
		{"a release that would not report it", "pao-v0.34.0", nil, ErrInvalid},
		{"latest unknown", "latest", func(f *fixture, _ *error) { f.svc.LatestRelease = nil }, ErrInvalid},
		{"latest unreachable", "latest", func(f *fixture, _ *error) {
			f.svc.LatestRelease = func(context.Context) (string, error) { return "", errors.New("offline") }
		}, ErrInvalid},
		{"no update", "pao-v1.1.0", func(f *fixture, _ *error) { f.svc.UpdateNode = nil }, ErrForbidden},
		{"no guard", "pao-v1.1.0", func(f *fixture, _ *error) { f.svc.Restarts = nil }, ErrForbidden},
		{"would not start", "pao-v1.1.0", func(_ *fixture, broken *error) { *broken = errors.New("bad channel") }, ErrInvalid},
		{"just restarted", "pao-v1.1.0", func(f *fixture, _ *error) { require.NoError(t, f.svc.Restarts.Take()) }, ErrRestartLoop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			asked, broken := withUpdate(t, f)
			if tc.set != nil {
				tc.set(f, broken)
			}
			_, err := f.svc.Update(ctx, access.Agent("admin"), tc.target)
			require.ErrorIs(t, err, tc.want)
			assert.Empty(t, f.gate.reqs, "refused before the operator is asked")
			assert.Empty(t, *asked)
		})
	}
}

func TestAnUpdateAllowedButNoLongerSafeIsNotStarted(t *testing.T) {
	f := newFixture(t)
	asked, broken := withUpdate(t, f)
	f.gate.during = func() { *broken = errors.New("bad channel") }
	_, err := f.svc.Update(context.Background(), access.Agent("admin"), "pao-v1.1.0")
	require.ErrorIs(t, err, ErrInvalid)
	assert.Empty(t, *asked)
	assert.Contains(t, f.log.String(), "node act failed")

	f = newFixture(t)
	_, _ = withUpdate(t, f)
	f.svc.UpdateNode = func(PendingUpdate) error { return errors.New("disk full") }
	_, err = f.svc.Update(context.Background(), access.Agent("admin"), "pao-v1.1.0")
	require.ErrorContains(t, err, "disk full")
	assert.Contains(t, f.log.String(), "node act failed")
}

func TestARefusedUpdateInstallsNothing(t *testing.T) {
	f := newFixture(t)
	asked, _ := withUpdate(t, f)
	f.gate.d = gate.Decision{Reason: "no"}
	_, err := f.svc.Update(context.Background(), access.Agent("admin"), "pao-v1.1.0")
	require.ErrorIs(t, err, ErrDenied)
	assert.Empty(t, *asked)
	assert.NoFileExists(t, f.svc.Restarts.Path, "a refused update is not counted")
}

func TestTheNodeThatComesBackReportsWhatCameOfTheUpdate(t *testing.T) {
	pending := PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0", Action: "pao.node_admin.update_node", Detail: map[string]any{"version": "pao-v1.1.0"}}
	for _, tc := range []struct {
		name    string
		ran     bool
		failed  string
		running string
		want    string
	}{
		{"done", true, "", "pao-v1.1.0", ""},
		{"rolled back", true, "rolled back update: the build stopped before it served", "pao-v1.0.0", "rolled back update"},
		{"never ran", false, "", "pao-v1.0.0", "without installing"},
		{"another build", true, "", "pao-v1.0.0", "came back running pao-v1.0.0, not pao-v1.1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.svc.Version = tc.running
			p := pending
			p.Ran, p.Failed = tc.ran, tc.failed
			err := f.svc.ReportUpdate(context.Background(), p)
			if tc.want == "" {
				require.NoError(t, err)
				assert.Contains(t, f.log.String(), "node act done")
				assert.Contains(t, f.warns[0], "was done", "the operator, who did not answer, is told it was done")
				return
			}
			require.ErrorContains(t, err, tc.want)
			assert.Contains(t, f.log.String(), "node act failed")
			require.Len(t, f.warns, 1)
			assert.Contains(t, f.warns[0], "pao.node_admin.update_node, asked for by agent:admin, failed")
			assert.Contains(t, f.warns[0], "version: pao-v1.1.0")
		})
	}
}

func TestAPendingUpdateIsKeptAcrossARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "node-update.json")
	_, ok, err := ReadUpdate(path)
	require.NoError(t, err)
	assert.False(t, ok)
	p := PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0", Action: "a", Answered: true, Detail: map[string]any{"version": "pao-v1.1.0"}}
	require.NoError(t, WriteUpdate(path, p))
	got, ok, err := ReadUpdate(path)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, p, got)
}
