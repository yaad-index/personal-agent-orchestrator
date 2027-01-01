package egresstest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
)

// NamespaceRestriction reports a kernel setting that prevents sandbox tests.
func NamespaceRestriction() string {
	for file, bad := range map[string]string{
		"/proc/sys/kernel/apparmor_restrict_unprivileged_userns": "1",
		"/proc/sys/kernel/unprivileged_userns_clone":             "0",
		"/proc/sys/user/max_user_namespaces":                     "0",
	} {
		if b, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(b)) == bad {
			return fmt.Sprintf("%s is %s", file, bad)
		}
	}
	return ""
}

var (
	paoBinOnce sync.Once
	paoBin     string
	paoBinErr  error
	// cannotConfine is why the built pao cannot confine a command here, as
	// a node decides at its start, or nil when it can.
	cannotConfine error
)

// CleanupSandboxBinary removes the shared build directory. Packages using
// SandboxBinary must call it from TestMain after m.Run returns.
func CleanupSandboxBinary() {
	if paoBin != "" {
		_ = os.RemoveAll(filepath.Dir(paoBin))
	}
}

// SandboxBinary builds pao once for tests that exercise real confinement. It
// reports false, and logs why, where the host cannot confine: a kernel
// setting that rules out user namespaces, or a probe of the built pao that
// fails as a node's would, as inside a sandbox that allows neither nested
// namespaces nor the mounts confinement makes. A node there runs its agents
// unconfined, so a test of confinement has nothing to run.
func SandboxBinary(t *testing.T) (string, bool) {
	t.Helper()
	if why := NamespaceRestriction(); why != "" {
		t.Logf("unprivileged user namespaces are off here: %s", why)
		return "", false
	}
	paoBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "pao-bin")
		if err != nil {
			paoBinErr = err
			return
		}
		paoBin = filepath.Join(dir, "pao")
		// In a linked worktree, Go can try to stamp the probe using an inaccessible enclosing repository.
		build := exec.Command("go", "build", "-buildvcs=false", "-o", paoBin, "github.com/yaad-index/personal-agent-orchestrator/cmd/pao")
		build.Stderr = os.Stderr
		if paoBinErr = build.Run(); paoBinErr == nil {
			cannotConfine = confine.Available(paoBin)
		}
	})
	require.NoError(t, paoBinErr)
	if cannotConfine != nil {
		t.Logf("%v", cannotConfine)
		return "", false
	}
	return paoBin, true
}

// NeedSystemRoots skips a test whose node injects a secret, as an injecting
// agent's trust file starts from the system's roots, where the host has no
// bundle of them.
func NeedSystemRoots(t *testing.T) {
	t.Helper()
	if _, err := proxy.SystemRoots(); err != nil {
		t.Skipf("injecting a secret needs the system's roots: %v", err)
	}
}
