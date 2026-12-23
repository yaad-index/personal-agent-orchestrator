//go:build linux && contract && spike

package codex

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

// Before exec, check the reader's actual mount and network namespace.
// Connect directly to the synthetic issuer's host loopback address so
// neither proxy variables nor DNS can account for the refusal.
const checkReaderNetwork = `
import os, socket, sys
assert os.access("/opt/login/auth.json", os.R_OK)
assert not os.access("/opt/login/auth.json", os.W_OK)
host, port = sys.argv[1].rsplit(":", 1)
try:
    socket.create_connection((host, int(port)), timeout=1).close()
except ConnectionRefusedError:
    os.execv(sys.argv[2], sys.argv[2:])
sys.exit("unexpected direct issuer access")
`

type renewalBuild struct {
	issued   atomic.Bool
	accepted atomic.Int32
}

// Issue the gated build before the reader reaches the expiry barrier.
// Only the original result may proceed to the normal renewal response.
func (b *renewalBuild) handle(t *testing.T, w http.ResponseWriter, r *http.Request, role, old, fresh string) bool {
	t.Helper()
	auth := r.Header.Get("Authorization")
	data, err := workerRequest(r)
	var req struct{ Model string }
	if err != nil || json.Unmarshal(data, &req) != nil {
		t.Error("invalid model request")
		w.WriteHeader(400)
		return true
	}
	if req.Model != "gpt-6.1-sol" || !strings.Contains(string(data), role+"-expired") {
		writeFixtureReply(w, "background")
		return true
	}
	if role != "writer" {
		if b.issued.CompareAndSwap(false, true) {
			if auth != "Bearer "+old {
				t.Error("reader already renewed before build")
			}
			writeWorkspaceProbe(w, linkedRenewal)
			return true
		}
		if !strings.Contains(string(data), "call_test") || !strings.Contains(string(data), "workspace-written") {
			t.Error("missing original build result")
			w.WriteHeader(400)
			return true
		}
		if auth == "Bearer "+fresh {
			b.accepted.Add(1)
		}
	}
	return false
}

func TestNativeWriterExit(t *testing.T) {
	t.Run("before-save", func(t *testing.T) { runRenewal(t, exitBeforeSave) })
	t.Run("after-save", func(t *testing.T) { runRenewal(t, exitAfterSave) })
}

func requireBuildInterruption(t *testing.T, home string) {
	t.Helper()
	require.Eventually(t, func() bool {
		entries, err := mirror.Replay(filepath.Dir(home), Reader{})
		if err != nil {
			return false
		}
		var messages []string
		var failures int
		for _, entry := range entries {
			if entry.Kind == core.KindMessage {
				messages = append(messages, entry.Text)
			}
			if entry.Kind == core.KindOther && entry.IsError && entry.Type == "task_complete" && entry.ID != "" {
				failures++
			}
		}
		return failures == 1 && len(messages) == 3 && messages[0] == "reader-first" && messages[1] == "reader-initial-answer" && messages[2] == "reader-expired"
	}, 25*time.Second, 150*time.Millisecond)
}

func TestNativeTwoReaders(t *testing.T) {
	runRenewal(t, twoReaders)
}

type renewalReader struct {
	role, home, chat, id string
	policy               core.Egress
	pane                 fixtureTmux
	server               *remoteSession
	binding              workerBinding
	build                renewalBuild
	lookups, decisions   atomic.Int32
}

func (r *renewalReader) checkBuild(t *testing.T, interrupted bool) {
	t.Helper()
	if interrupted {
		requireBuildInterruption(t, r.home)
		require.True(t, r.binding.matchesStatus(t, r.server.socket, r.id, "systemError"))
		require.False(t, r.binding.matches(t, r.server.socket, r.id))
		require.Zero(t, r.build.accepted.Load())
	} else {
		require.Equal(t, r.id, renewalRollout(t, r.home, r.role+"-expired", r.role+"-renewed-answer"))
		require.Equal(t, int32(1), r.build.accepted.Load())
		require.True(t, r.binding.matches(t, r.server.socket, r.id))
	}
	require.Equal(t, int32(1), r.decisions.Load())
	work := filepath.Join(filepath.Dir(r.home), "work")
	code, err := os.ReadFile(filepath.Join(work, "result.py"))
	require.NoError(t, err)
	require.Equal(t, workerSource, string(code))
	builds, err := os.ReadFile(filepath.Join(work, "builds"))
	require.NoError(t, err)
	require.Equal(t, "passed\n", string(builds))
}

func requireWorkerConversation(t *testing.T, home, role string) {
	t.Helper()
	entries, err := mirror.Replay(filepath.Dir(home), Reader{})
	require.NoError(t, err)
	var messages []string
	for _, entry := range entries {
		if entry.Kind == core.KindMessage {
			messages = append(messages, entry.Text)
		}
	}
	require.Equal(t, []string{role + "-first", role + "-initial-answer", role + "-expired", role + "-renewed-answer"}, messages)
}
