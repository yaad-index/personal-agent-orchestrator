//go:build linux && contract && spike

package codex_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/daemon"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

func TestWriterDaemonProcess(t *testing.T) {
	if os.Getenv("PAO_TEST_RECHECK") != "1" {
		return
	}
	var f codex.WriterFixture
	require.NoError(t, json.NewDecoder(os.Stdin).Decode(&f))
	state := filepath.Dir(f.Record)
	p := f.Profile
	p.Tags = []string{"team", "alice"}
	p.AssignedHome = true
	p.Startup.ReadyTimeout = time.Second
	cfg := &config.Config{Orchestrator: config.Orchestrator{
		Node: "n1", Owner: "alice", StateDir: state, TmuxSocket: f.Tmux, MessageWindow: 100, Level: 1,
		Gate: config.Gate{AutoAllow: []string{"read"}, AskTimeout: 5 * time.Second},
	}, Profiles: []core.Profile{p}}
	// The operator can still address the worker after the restart,
	// but the worker's own list grant has been withdrawn.
	grants := `{"version":1,"grants":[{"subject":"operator","kind":"agent","tag":"team"}]}`
	if f.Stage == "adopt" {
		grants = `{"version":1,"grants":[{"subject":"operator","kind":"agent","tag":"team"},{"subject":"agent:probe","kind":"agent","tag":"team"}]}`
	}
	require.NoError(t, os.WriteFile(filepath.Join(state, "grants.json"), []byte(grants), 0600))
	if f.Stage == "reject" {
		f.Record += ".stale"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	drivers := builtin.Table()
	drivers[p.Backend] = f.Driver(t, ctx)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	done := make(chan error, 1)
	client := local.Client{URL: "http://" + ln.Addr().String(), Token: "synthetic"}
	go func() {
		done <- daemon.RunContract(ctx, cfg, client.Token, daemon.Options{Listener: ln, MirrorPoll: 10 * time.Millisecond}, drivers)
	}()
	info, err := client.Node(ctx)
	require.NoError(t, err)
	require.Len(t, info.Agents, 1)
	agent := info.Agents[0]
	require.Equal(t, p.Name, agent.Name)
	if f.Stage == "reject" {
		require.False(t, agent.Stale)
		require.NoFileExists(t, filepath.Join(state, "agent-tokens", p.Name))
		require.Equal(t, "stopped", agent.State)
		rep, err := client.Post(ctx, "human", "must stay blocked", "name", p.Name)
		require.NoError(t, err)
		require.Len(t, rep.Results, 1)
		require.NotEmpty(t, rep.Results[0].Error)
		require.False(t, rep.Results[0].Launched)
		entries, err := mirror.Replay(p.Transcript.Path, codex.Reader{})
		require.NoError(t, err)
		require.NotEmpty(t, entries)
		require.Equal(t, "resumed reply", entries[len(entries)-1].Text)
	} else {
		require.True(t, agent.Stale)
		require.FileExists(t, filepath.Join(state, "agent-tokens", p.Name))
		require.Equal(t, "running", agent.State)
	}
	switch f.Stage {
	case "resume":
		// A successful adoption must not allow later pastes after loss of
		// the saved identity. The same daemon can resume once it returns.
		require.NoError(t, os.Rename(f.Record, f.Record+".away"))
		blocked, err := client.Post(ctx, "human", "checkpoint missing", "name", p.Name)
		require.NoError(t, err)
		require.Len(t, blocked.Results, 1)
		require.Contains(t, blocked.Results[0].Error, "readiness")
		require.NoError(t, os.Rename(f.Record+".away", f.Record))
		verifyResumedReply(t, ctx, client, p, "after restart", "resumed reply", "restart_13", false)
	case "adopt":
		verifyResumedReply(t, ctx, client, p, "before restart", "adopted reply", "restart_10", true)
	}
	cancel()
	require.NoError(t, <-done)
	fmt.Println("daemon verified")
}

func verifyResumedReply(t *testing.T, ctx context.Context, client local.Client, p core.Profile, question, answer, id string, visible bool) {
	t.Helper()
	opened := make(chan struct{})
	events := make(chan local.MessageJSON, 8)
	stream := make(chan error, 1)
	go func() {
		stream <- client.StreamOpened(ctx, func() { close(opened) }, func(m local.MessageJSON) {
			if m.Sender == p.Name && m.Kind == "content" {
				select {
				case events <- m:
				case <-ctx.Done():
				}
			}
		})
	}()
	select {
	case <-opened:
	case err := <-stream:
		t.Fatalf("stream closed before delivery: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	rep, err := client.Post(ctx, "human", question, "name", p.Name)
	require.NoError(t, err)
	require.Len(t, rep.Results, 1)
	require.Empty(t, rep.Results[0].Error)
	require.False(t, rep.Results[0].Launched)
	select {
	case m := <-events:
		require.Equal(t, answer, m.Text)
	case err := <-stream:
		t.Fatalf("stream closed before reply: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	entries, err := mirror.Replay(p.Transcript.Path, codex.Reader{})
	require.NoError(t, err)
	n := len(entries)
	require.GreaterOrEqual(t, n, 4)
	require.Equal(t, answer, entries[n-1].Text)
	var seen bool
	count := 0
	for _, e := range entries {
		if e.Role == "user" && e.Text == question {
			seen = true
		}
		if e.Kind == core.KindToolResult && e.ToolID == id {
			count++
			require.True(t, seen)
			var result struct {
				Agents []struct{ Name, State string }
			}
			_, raw, ok := strings.Cut(e.Text, "Output:\n")
			require.True(t, ok)
			require.NoError(t, json.Unmarshal([]byte(raw), &result))
			require.NotNil(t, result.Agents)
			if visible {
				require.Len(t, result.Agents, 1)
				require.Equal(t, p.Name, result.Agents[0].Name)
				require.Equal(t, "running", result.Agents[0].State)
			} else {
				require.Empty(t, result.Agents)
			}
		}
	}
	require.Equal(t, 1, count)
	info, err := client.Node(ctx)
	require.NoError(t, err)
	require.Len(t, info.Agents, 1)
	require.False(t, info.Agents[0].Stale)
}
