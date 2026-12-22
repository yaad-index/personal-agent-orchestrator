//go:build linux && contract && spike

package codex

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

// Exercise the installed client with a synthetic workspace credential.
// The worker only reaches local fixtures, never a live workspace.
func TestNativeWorkspaceToken(t *testing.T) { runWorkerTrial(t, workspaceToken, nil) }

type workspaceCredential struct {
	token                     string
	bundles, rejected, denied atomic.Int32
	revoked                   atomic.Bool
	status                    func() (string, error)
}

func (s *workspaceCredential) identify(t *testing.T, w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" || r.URL.Path != "/api/accounts/v1/user-auth-credential/whoami" || r.Header.Get("Authorization") != "Bearer "+s.token {
		t.Error("unexpected identity request")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if s.revoked.Load() {
		s.rejected.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprint(w, `{"email":"operator@example.test","chatgpt_user_id":"fixture-owner","chatgpt_account_id":"fixture","chatgpt_plan_type":"business","chatgpt_account_is_fedramp":false}`)
}

func (s *workspaceCredential) enroll(t *testing.T, pao string, args []string, home string) {
	t.Helper()
	run := func(input string, opts ...string) (string, error) {
		argv := slices.Concat(args, []string{"--", "/opt/codex"}, opts)
		cmd := exec.CommandContext(t.Context(), pao, argv...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
		requireNoFixtureToken(t, strings.Join(cmd.Args, " "), s.token)
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		requireNoFixtureToken(t, string(out), s.token)
		return string(out), err
	}
	output, err := run(s.token+"\n", "-c", "forced_chatgpt_workspace_id=wrong", "login", "--with-access-token")
	require.Error(t, err)
	require.Contains(t, output, "restricted to workspace")
	require.NoFileExists(t, filepath.Join(home, "auth.json"))
	_, err = run(s.token+"\n", "login", "--with-access-token")
	require.NoError(t, err)
	s.status = func() (string, error) { return run("", "login", "status") }
	output, err = s.status()
	require.NoError(t, err)
	require.Contains(t, output, "Logged in using personal access token")
}

func (s *workspaceCredential) check(t *testing.T, home string) {
	t.Helper()
	root := filepath.Dir(home)
	info, err := os.Lstat(filepath.Join(home, "auth.json"))
	require.NoError(t, err)
	require.True(t, info.Mode().IsRegular())
	require.Zero(t, info.Mode().Perm()&0077)
	entries, err := mirror.Replay(root, Reader{})
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(entries, func(e core.Entry) bool {
		return e.Kind == core.KindToolResult && strings.Contains(e.Text, "workspace-written")
	}))
	raw, err := os.ReadFile(filepath.Join(root, "work/result.py"))
	require.NoError(t, err)
	require.Equal(t, workerSource, string(raw))
	s.scan(t, root, filepath.Join(home, "auth.json"))
}

func (s *workspaceCredential) scan(t *testing.T, root, except string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && path != except {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(data), s.token) {
				t.Errorf("credential in %s", filepath.Base(path))
			}
		}
		return nil
	}))
}

func (s *workspaceCredential) bundle(t *testing.T, w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+s.token || r.Header.Get("ChatGPT-Account-ID") != "fixture" {
		t.Error("wrong config identity")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	s.bundles.Add(1)
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprint(w, "{}")
}

func (s *workspaceCredential) verifyMethod(t *testing.T, socket string) {
	t.Helper()
	c, _ := inspectFixtureServer(t, socket)
	defer func() { _ = c.Close() }()
	data := fixtureRPC(t, c, "getAuthStatus", map[string]bool{"includeToken": false, "refreshToken": false})
	requireNoFixtureToken(t, string(data), s.token)
	var status struct {
		AuthMethod string
		AuthToken  *string
	}
	require.NoError(t, json.Unmarshal(data, &status))
	require.Equal(t, "personalAccessToken", status.AuthMethod)
	require.Nil(t, status.AuthToken)
}

func (s *workspaceCredential) requireFailedTurn(t *testing.T, socket, id string) {
	t.Helper()
	c, _ := inspectFixtureServer(t, socket)
	defer func() { _ = c.Close() }()
	var turnID, lastStatus string
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
		data := fixtureRPC(t, c, "thread/read", map[string]any{"threadId": id, "includeTurns": true})
		requireNoFixtureToken(t, string(data), s.token)
		var result struct {
			Thread struct {
				Turns []struct {
					ID, Status string
					Items      []struct{ Type string }
				}
			}
		}
		require.NoError(t, json.Unmarshal(data, &result))
		turns := result.Thread.Turns
		if len(turns) < 2 {
			continue
		}
		require.Len(t, turns, 2)
		if turnID == "" {
			turnID = turns[1].ID
			require.NotEmpty(t, turnID)
		}
		require.Equal(t, turnID, turns[1].ID)
		if lastStatus != turns[1].Status {
			lastStatus = turns[1].Status
			t.Logf("revoked turn status %q", lastStatus)
		}
		// During finalization thread/read can briefly report interrupted.
		// Wait for failure on this same turn. Never accept interruption alone.
		if lastStatus == "inProgress" || lastStatus == "interrupted" {
			continue
		}
		require.Equal(t, "failed", lastStatus)
		require.Positive(t, s.denied.Load())
		require.Len(t, turns[1].Items, 1)
		require.Equal(t, "userMessage", turns[1].Items[0].Type)
		return
	}
	t.Fatalf("no confirmed failure after workspace revocation, last status %q", lastStatus)
}
