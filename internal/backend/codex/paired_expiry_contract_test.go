//go:build linux && contract && spike

package codex

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	egressproxy "github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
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

func TestNativeReaderDenial(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native executable")
	}
	trial := &pairedExpiry{fresh: rand.Text(), updated: make(chan struct{}), result: make(chan struct{}), blocked: make(chan struct{})}
	runCommonHome(t, bin, linkedLogin, trial)
	require.GreaterOrEqual(t, trial.refusals.Load(), int32(2))
	require.GreaterOrEqual(t, trial.rejected.Load(), int32(2))
	require.Equal(t, int32(1), trial.retried.Load())
	t.Logf("refused tunnels=%d stale requests=%d", trial.refusals.Load(), trial.rejected.Load())
}

func TestNativeProactiveExpiry(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native executable")
	}
	for _, simultaneous := range []bool{false, true} {
		t.Run(fmt.Sprintf("simultaneous=%t", simultaneous), func(t *testing.T) {
			e := &pairedExpiry{proactive: true, simultaneous: simultaneous, fresh: rand.Text()}
			runCommonHome(t, bin, privateHistory, e)
		})
	}
}

// A synthetic bearer inside the pinned CLI's five-minute refresh window.
func nearExpiryBearer() string {
	claims := fmt.Sprintf(`{"exp":%d}`, time.Now().Add(3*time.Minute).Unix())
	return "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".fixture"
}

func (e *pairedExpiry) launchPair(t *testing.T, ctx context.Context, plane *control.Plane, profiles []core.Profile, home string) {
	t.Helper()
	saved := func() bool {
		b, err := os.ReadFile(filepath.Join(home, "auth.json"))
		var auth struct {
			Tokens struct {
				Access string `json:"access_token"`
			}
		}
		return err == nil && json.Unmarshal(b, &auth) == nil && auth.Tokens.Access == e.fresh
	}
	if e.simultaneous {
		done := make(chan error, len(profiles))
		for _, p := range profiles {
			go func() { done <- plane.Launch(ctx, p) }()
		}
		for range profiles {
			assert.NoError(t, <-done)
		}
		require.Eventually(t, func() bool { return e.attempts.Load() == 2 && saved() }, 8*time.Second, 50*time.Millisecond)
		return
	}
	for _, p := range profiles {
		require.NoError(t, plane.Launch(ctx, p))
		require.Eventually(t, saved, 8*time.Second, 50*time.Millisecond)
		require.Equal(t, int32(1), e.attempts.Load())
	}
}

type pairedExpiry struct {
	blocked           chan struct{}
	refusals          atomic.Int32
	result            chan struct{}
	rejected, retried atomic.Int32
	proactive         bool
	simultaneous      bool
	fresh             string
	attempts          atomic.Int32
	once              sync.Once
	updated           chan struct{}
}

func (e *pairedExpiry) reader(name string) bool {
	return e != nil && e.result != nil && name == "right"
}

// Only reactive cases reject a foreground request. In the staggered
// case the second 401 arrives after a successful reload is possible.
func (e *pairedExpiry) expire(t *testing.T, w http.ResponseWriter, name string, old bool) bool {
	if e.proactive {
		// No provider 401 is needed to trigger a proactive refresh.
		if old {
			t.Error("foreground request used the original bearer")
		}
		return false
	}
	if !old {
		e.once.Do(func() { close(e.updated) })
		return false
	}
	if name == "right" && !e.simultaneous && e.blocked == nil {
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
	srv := httptest.NewServer(e.issuerHandler(t))
	t.Cleanup(srv.Close)
	return "CODEX_REFRESH_TOKEN_URL_OVERRIDE=" + srv.URL + "/oauth/token"
}

func (e *pairedExpiry) issuerHandler(t *testing.T) http.HandlerFunc {
	t.Helper()
	var submitted sync.Map
	duplicate := make(chan struct{})
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Token string `json:"refresh_token"`
		}
		if r.Method != "POST" || r.URL.Path != "/oauth/token" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Token != "synthetic" {
			t.Error("unexpected exchange")
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		pane := r.URL.Query().Get("pane")
		if e.blocked != nil {
			if pane != "" {
				t.Error("unexpected pane override")
			}
			pane = "left"
		}
		if e.reader(pane) {
			t.Error("reader attempted its own exchange")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if _, repeat := submitted.LoadOrStore(pane, true); repeat || (pane != "left" && pane != "right") {
			t.Error("expected at most one exchange per named pane")
		}
		switch e.attempts.Add(1) {
		case 1:
			if e.blocked != nil {
				select {
				case <-e.blocked:
				case <-time.After(8 * time.Second):
					t.Error("reader did not retry renewal")
				}
			}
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
	}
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

// Both native hosts terminate at synthetic TLS fixtures. Only the writer
// can reach the issuer. PAO rejects the reader's CONNECT before TLS.
func (e *pairedExpiry) denialRoutes(t *testing.T, model http.Handler) map[string][]string {
	t.Helper()
	chat, chatCA := egresstest.TunnelTLS(t, "chatgpt.com", model)
	auth, authCA := egresstest.TunnelTLS(t, "auth.openai.com", e.issuerHandler(t))
	roots := renewalRoots(t, chatCA, authCA)
	routing := renewalRouting{issuer: auth, readerLookup: func() {
		// Hold the writer until the reader has tried renewal twice.
		if e.refusals.Add(1) == 2 {
			close(e.blocked)
		}
	}}
	routes := map[string][]string{}
	for name, role := range map[string]string{"left": "writer", "right": "reader"} {
		eg := routing.open(t, role, chat)
		routes[name] = append(eg.Env, "SSL_CERT_FILE="+roots, "OPENAI_API_KEY=wrong-key")
	}
	return routes
}

func renewalRoots(t *testing.T, certs ...string) string {
	t.Helper()
	roots := filepath.Join(t.TempDir(), "roots")
	var pem []byte
	for _, path := range certs {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		pem = append(pem, data...)
	}
	require.NoError(t, os.WriteFile(roots, pem, 0600))

	return roots
}

type renewalRouting struct {
	issuer       string
	readerLookup func()
}

// ADR 0125 makes public egress open by default. Only this fixture
// has per-role routing. Never resolve a name or dial upstream on the host.
func (r renewalRouting) open(t *testing.T, role, chat string) core.Egress {
	t.Helper()
	d := &egressproxy.Driver{Dir: t.TempDir()}
	d.LookupNetIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		ip := "127.0.0.1" // PAO blocks inward addresses before dialing.
		switch host {
		case "chatgpt.com":
			ip = "192.0.2.1"
		case "auth.openai.com":
			if role == "writer" {
				ip = "192.0.2.2"
			}
			if role == "reader" {
				r.readerLookup()
			}
		}
		return []netip.Addr{netip.MustParseAddr(ip)}, nil
	}
	d.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		var local string
		switch {
		case addr == "192.0.2.1:443":
			local = chat
		case addr == "192.0.2.2:443" && role == "writer":
			local = r.issuer
		}
		if local == "" {
			return nil, fmt.Errorf("unexpected destination %q", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, local)
	}
	eg, err := d.Open(t.Context(), role, core.EgressPolicy{Open: true})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, d.Close(role)) })
	return eg
}
