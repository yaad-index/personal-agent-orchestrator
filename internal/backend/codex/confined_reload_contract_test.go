//go:build linux && contract && spike

package codex

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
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
	if role == "reader" {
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
