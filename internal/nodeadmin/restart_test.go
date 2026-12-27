package nodeadmin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// clock is a settable time for the loop guard.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock                   { return &clock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)} }
func restartsFile(t *testing.T) string {
	return filepath.Join(t.TempDir(), "state", "agent-restarts.json")
}
func guardAt(path string, c *clock) *RestartGuard { return &RestartGuard{Path: path, Now: c.now} }

// withRestart gives the fixture's service a restart that counts, a guard on
// clock c, and a check that passes until broken is set.
func withRestart(t *testing.T, f *fixture, c *clock) (restarts *atomic.Int32, broken *error) {
	t.Helper()
	restarts = &atomic.Int32{}
	broken = new(error)
	f.svc.RestartNode = func() { restarts.Add(1) }
	f.svc.RestartCheck = func() error { return *broken }
	f.svc.Restarts = guardAt(restartsFile(t), c)
	return restarts, broken
}

func TestARestartIsItsOwnGatedActAndRestartsOnceAllowed(t *testing.T) {
	f := newFixture(t)
	restarts, _ := withRestart(t, f, newClock())
	out, err := f.svc.Restart(context.Background(), access.Agent("admin"), "  apply the new account  ")
	require.NoError(t, err)
	assert.Equal(t, int32(1), restarts.Load())
	assert.Equal(t, "pao.node_admin.restart_node", out.Action)
	require.Len(t, f.gate.reqs, 1)
	assert.Equal(t, "pao.node_admin.restart_node", f.gate.reqs[0].Tool)
	assert.Equal(t, "admin", f.gate.reqs[0].Agent)
	assert.JSONEq(t, `{"kind":"restart_node","tier":"node-admin","reason":"apply the new account"}`, string(f.gate.reqs[0].Input))
	assert.FileExists(t, f.svc.Restarts.Path)
	assert.Contains(t, f.log.String(), "node act authorized")
	assert.Contains(t, f.log.String(), "node act done")
}

func TestAllowingAWriteNeverAllowsARestart(t *testing.T) {
	f := newFixture(t)
	restarts, _ := withRestart(t, f, newClock())
	// A gate that lets every configuration write through, as a remembered
	// allow or a rule for those acts would, and asks about anything else
	// without an answer.
	allowWrites := &toolGate{allow: map[string]bool{"pao.node_admin.create_tag": true}}
	f.svc.Gate = allowWrites
	_, err := f.svc.Write(context.Background(), access.Agent("admin"), "create_tag", config.EditTag(config.Create, "review", "{}"))
	require.NoError(t, err)
	assert.Zero(t, restarts.Load(), "a write never restarts the node")
	_, err = f.svc.Restart(context.Background(), access.Agent("admin"), "apply it")
	require.ErrorIs(t, err, ErrDenied)
	assert.Zero(t, restarts.Load())
	assert.Equal(t, []string{"pao.node_admin.create_tag", "pao.node_admin.restart_node"}, allowWrites.asked)
	assert.NoFileExists(t, f.svc.Restarts.Path, "a refused restart is not counted")
}

// toolGate allows only the actions named in allow.
type toolGate struct {
	allow map[string]bool
	asked []string
}

func (g *toolGate) Decide(_ context.Context, r gate.Request) gate.Decision {
	g.asked = append(g.asked, r.Tool)
	if g.allow[r.Tool] {
		return gate.Decision{Allow: true, Via: "rule", Reason: "allowed"}
	}
	return gate.Decision{Reason: "no answer"}
}

func TestARestartNeedsAReasonANodeTagAndAGuard(t *testing.T) {
	f := newFixture(t)
	restarts, _ := withRestart(t, f, newClock())
	ctx := context.Background()
	_, err := f.svc.Restart(ctx, access.Agent("admin"), "  ")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = f.svc.Restart(ctx, access.Agent("admin"), string(make([]byte, maxReason+1)))
	require.ErrorIs(t, err, ErrInvalid)
	_, err = f.svc.Restart(ctx, access.Agent("none"), "why")
	require.ErrorIs(t, err, ErrForbidden)
	_, err = f.svc.Restart(ctx, access.Operator, "why")
	require.ErrorIs(t, err, ErrForbidden)
	guard := f.svc.Restarts
	f.svc.Restarts = nil
	_, err = f.svc.Restart(ctx, access.Agent("admin"), "why")
	require.ErrorIs(t, err, ErrForbidden)
	f.svc.Restarts, f.svc.RestartNode = guard, nil
	_, err = f.svc.Restart(ctx, access.Agent("admin"), "why")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Empty(t, f.gate.reqs)
	assert.Zero(t, restarts.Load())
}

func TestTheLoopGuardRefusesARestartTooSoonAfterTheLast(t *testing.T) {
	f := newFixture(t)
	c := newClock()
	restarts, _ := withRestart(t, f, c)
	ctx := context.Background()
	_, err := f.svc.Restart(ctx, access.Agent("admin"), "first")
	require.NoError(t, err)
	c.advance(DefaultRestartGap - time.Second)
	_, err = f.svc.Restart(ctx, access.Agent("admin"), "again")
	require.ErrorIs(t, err, ErrRestartLoop)
	assert.Len(t, f.gate.reqs, 1, "a restart the guard refuses never reaches the gate")
	c.advance(time.Second)
	_, err = f.svc.Restart(ctx, access.Agent("admin"), "again")
	require.NoError(t, err)
	assert.Equal(t, int32(2), restarts.Load())
}

func TestTheLoopGuardRefusesTooManyRestartsWithinTheWindowAcrossARestart(t *testing.T) {
	c := newClock()
	path := restartsFile(t)
	for range DefaultRestartMax {
		// Each restart ends the process: a new guard reads what the last
		// recorded.
		require.NoError(t, guardAt(path, c).Take())
		c.advance(DefaultRestartGap)
	}
	err := guardAt(path, c).Take()
	require.ErrorIs(t, err, ErrRestartLoop)
	assert.Contains(t, err.Error(), "3 times")
	// The first restart leaves the window an hour after it was made.
	c.advance(DefaultRestartWindow - DefaultRestartMax*DefaultRestartGap - time.Second)
	require.ErrorIs(t, guardAt(path, c).Check(), ErrRestartLoop)
	c.advance(time.Second)
	require.NoError(t, guardAt(path, c).Take())
}

func TestTwoRestartsAskedTogetherCannotBothPass(t *testing.T) {
	g := guardAt(restartsFile(t), newClock())
	var wg sync.WaitGroup
	var passed atomic.Int32
	for range 8 {
		wg.Go(func() {
			if g.Take() == nil {
				passed.Add(1)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), passed.Load())
}

func TestADamagedOrUnwritableRecordRefusesTheRestart(t *testing.T) {
	path := restartsFile(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("not json"), 0o600))
	err := guardAt(path, newClock()).Check()
	require.ErrorIs(t, err, ErrRestartLoop)
	assert.Contains(t, err.Error(), "damaged")
	require.ErrorIs(t, (&RestartGuard{}).Check(), ErrRestartLoop)

	// A restart that could not be recorded is refused after the gate, and
	// the operator is told the authorized act failed.
	f := newFixture(t)
	restarts, _ := withRestart(t, f, newClock())
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root writing")
	}
	readOnly := filepath.Join(t.TempDir(), "state")
	require.NoError(t, os.MkdirAll(readOnly, 0o500))
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o700) })
	f.svc.Restarts.Path = filepath.Join(readOnly, "agent-restarts.json")
	f.gate.d = gate.Decision{Allow: true, Via: "rule", Reason: "allowed"}
	_, err = f.svc.Restart(context.Background(), access.Agent("admin"), "why")
	require.ErrorIs(t, err, ErrRestartLoop)
	assert.Zero(t, restarts.Load())
	require.NotEmpty(t, f.warns)
	assert.Contains(t, f.warns[len(f.warns)-1], "failed")
}

func TestARestartTheNodeWouldNotComeBackFromIsRefused(t *testing.T) {
	f := newFixture(t)
	restarts, broken := withRestart(t, f, newClock())
	ctx := context.Background()
	*broken = errors.New("pao.yaml does not load")
	_, err := f.svc.Restart(ctx, access.Agent("admin"), "why")
	require.ErrorIs(t, err, ErrInvalid)
	assert.Contains(t, err.Error(), "pao.yaml does not load")
	assert.Empty(t, f.gate.reqs)

	// Broken while the operator was asked: checked again once allowed.
	*broken = nil
	f.gate.during = func() { *broken = errors.New("edited meanwhile") }
	_, err = f.svc.Restart(ctx, access.Agent("admin"), "why")
	require.ErrorIs(t, err, ErrInvalid)
	assert.Zero(t, restarts.Load())
	assert.NoFileExists(t, f.svc.Restarts.Path)
	assert.Contains(t, f.log.String(), "node act failed")
}

func TestARefusedRestartRestartsNothingAndIsNotCounted(t *testing.T) {
	f := newFixture(t)
	restarts, _ := withRestart(t, f, newClock())
	f.gate.d = gate.Decision{Reason: "denied"}
	_, err := f.svc.Restart(context.Background(), access.Agent("admin"), "why")
	require.ErrorIs(t, err, ErrDenied)
	assert.Zero(t, restarts.Load())
	assert.NoFileExists(t, f.svc.Restarts.Path)

	// A tag taken away while the operator was asked takes the restart with it.
	f.gate.d = gate.Decision{Allow: true, Via: "operator"}
	f.gate.during = func() { f.tags["admin"] = nil }
	_, err = f.svc.Restart(context.Background(), access.Agent("admin"), "why")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Zero(t, restarts.Load())
	assert.NoFileExists(t, f.svc.Restarts.Path)
}

func TestARestartNoOperatorAnsweredForIsToldOf(t *testing.T) {
	f := newFixture(t)
	withRestart(t, f, newClock())
	f.gate.d = gate.Decision{Allow: true, Via: "mode", Reason: "yolo"}
	_, err := f.svc.Restart(context.Background(), access.Agent("admin"), "apply the new account")
	require.NoError(t, err)
	require.Len(t, f.warns, 2)
	assert.Contains(t, f.warns[0], "pao.node_admin.restart_node was authorized")
	assert.Contains(t, f.warns[0], "reason: apply the new account")
	assert.Contains(t, f.warns[1], "was done")
	assert.Contains(t, f.warns[1], "asked to stop and start again")
}
