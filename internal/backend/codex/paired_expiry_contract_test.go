//go:build linux && contract && spike

package codex

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// This is a characterization of the pinned CLI. A pass in the simultaneous
// case reproduces a lost turn, not safe concurrent subscription support.
func TestNativePairedExpiry(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native executable")
	}
	for _, simultaneous := range []bool{false, true} {
		t.Run(fmt.Sprintf("simultaneous=%t", simultaneous), func(t *testing.T) {
			e := &pairedExpiry{simultaneous: simultaneous, fresh: rand.Text(), updated: make(chan struct{})}
			runCommonHome(t, bin, privateHistory, e)
		})
	}
}

// Keep a reader's tool result in flight while the writer renews the
// synthetic login. Only after the writer uses the replacement does the
// model reject the reader's old bearer.
func TestNativeReaderReload(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native executable")
	}
	trial := &pairedExpiry{fresh: rand.Text(), updated: make(chan struct{}), result: make(chan struct{})}
	runCommonHome(t, bin, linkedLogin, trial)
	require.Equal(t, int32(1), trial.rejected.Load())
	require.Equal(t, int32(1), trial.retried.Load())
}

type pairedExpiry struct {
	result            chan struct{}
	rejected, retried atomic.Int32
	simultaneous      bool
	fresh             string
	attempts          atomic.Int32
	once              sync.Once
	updated           chan struct{}
}

func (e *pairedExpiry) reader(name string) bool {
	return e != nil && e.result != nil && name == "right"
}

// Both panes have already submitted the old bearer. In the staggered
// case the second 401 arrives after a successful reload is possible.
func (e *pairedExpiry) expire(t *testing.T, w http.ResponseWriter, name string, old bool) bool {
	if !old {
		e.once.Do(func() { close(e.updated) })
		return false
	}
	if name == "right" && !e.simultaneous {
		select {
		case <-e.updated:
		case <-time.After(8 * time.Second):
			t.Error("first pane never used the new bearer")
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = fmt.Fprint(w, `{"error":{"code":"token_expired","message":"fixture expired"}}`)
	return true
}

func (e *pairedExpiry) issuer(t *testing.T) string {
	t.Helper()
	duplicate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Token string `json:"refresh_token"`
		}
		if r.Method != "POST" || r.URL.Path != "/oauth/token" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Token != "synthetic" {
			t.Error("unexpected exchange")
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch e.attempts.Add(1) {
		case 1:
			// Hold the first reply until the peer has presented the same grant.
			if e.simultaneous {
				select {
				case <-duplicate:
				case <-time.After(6 * time.Second):
					t.Error("no concurrent exchange observed")
				}
			}
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"replacement"}`, e.fresh)
		case 2:
			close(duplicate)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"error":{"code":"refresh_token_reused","message":"already rotated"}}`)
		default:
			t.Error("repeated redemption")
			w.WriteHeader(403)
		}
	}))
	t.Cleanup(srv.Close)
	return "CODEX_REFRESH_TOKEN_URL_OVERRIDE=" + srv.URL + "/oauth/token"
}

func (e *pairedExpiry) failedPane(t *testing.T, ctx context.Context, driver *tmux.Driver, profiles []core.Profile) string {
	t.Helper()
	var failed string
	require.Eventually(t, func() bool {
		for _, p := range profiles {
			pane, _ := driver.Capture(ctx, p.Name)
			if strings.Contains(pane, "already used") && strings.Contains(pane, "sign in again") {
				failed = p.Name
				return true
			}
		}
		return false
	}, 10*time.Second, 100*time.Millisecond)
	require.Equal(t, int32(2), e.attempts.Load())
	return failed
}
