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
)

// SandboxBinary builds pao once for tests that exercise real confinement.
func SandboxBinary(t *testing.T) (string, bool) {
	t.Helper()
	if NamespaceRestriction() != "" {
		return "", false
	}
	paoBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "pao-bin")
		if err != nil {
			paoBinErr = err
			return
		}
		paoBin = filepath.Join(dir, "pao")
		build := exec.Command("go", "build", "-o", paoBin, "github.com/yaad-index/personal-agent-orchestrator/cmd/pao")
		build.Stderr = os.Stderr
		paoBinErr = build.Run()
	})
	require.NoError(t, paoBinErr)
	return paoBin, true
}
