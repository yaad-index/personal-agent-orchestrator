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
	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/daemon"
)

func TestNativeRestartProcess(t *testing.T) {
	if os.Getenv("PAO_NATIVE_RESTART") != "1" {
		return
	}
	var f codex.NativeRestart
	require.NoError(t, json.NewDecoder(os.Stdin).Decode(&f))
	const workspace = "11111111-1111-4111-8111-111111111111"
	for i := range f.Profiles {
		f.Profiles[i].Account, f.Profiles[i].WorkspaceID = "work", workspace
		f.Profiles[i].Compact.Reader = codex.Name
		f.Profiles[i].Compact.Window = 32000
		f.Profiles[i].Tags = []string{"team", "alice"}
		f.Profiles[i].User = "alice"
		f.Profiles[i].Startup.ReadyTimeout = time.Second
	}
	cfg := &config.Config{Orchestrator: config.Orchestrator{Node: "n1", Owner: "alice", StateDir: f.State, TmuxSocket: f.Socket, MessageWindow: 100, Level: 1}, Profiles: f.Profiles}
	enabled := true
	cfg.Orchestrator.Accounts = []config.Account{{Name: "work", WorkspaceID: workspace, Metered: &enabled, Reader: "codex-subscription"}}
	grants := `{"version":1,"grants":[{"subject":"operator","kind":"agent","tag":"team"}]}`
	require.NoError(t, os.WriteFile(filepath.Join(f.State, "grants.json"), []byte(grants), 0600))
	if f.Phase == "reject" {
		require.NoError(t, os.Remove(f.Events["left"]+".claim"))
	}
	drivers := builtin.Table()
	drivers[codex.Name] = f.Driver()
	ctx, cancel := context.WithTimeout(t.Context(), 17*time.Second)
	defer cancel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	done := make(chan error, 1)
	client := client.Client{URL: "http://" + ln.Addr().String(), Token: "synthetic"}
	go func() {
		done <- daemon.RunContract(ctx, cfg, client.Token, daemon.Options{Listener: ln, MirrorPoll: 10 * time.Millisecond}, drivers)
	}()
	info, err := client.Node(ctx)
	require.NoError(t, err)
	require.Len(t, info.Agents, 2)
	for _, a := range info.Agents {
		if f.Phase == "reject" && a.Name == "left" {
			require.Equal(t, "stopped", a.State)
			continue
		}
		require.Equal(t, "running", a.State)
		if f.Phase != "reject" {
			checkNativeWatch(t, ctx, client, f, a.Name)
		}
	}
	cancel()
	require.NoError(t, <-done)
	fmt.Println("native restart verified")
}

func checkNativeWatch(t *testing.T, ctx context.Context, c client.Client, f codex.NativeRestart, name string) {
	t.Helper()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	if f.Phase == "second" {
		claim := f.Events[name] + ".claim"
		require.NoError(t, os.Rename(claim, claim+".away"))
		blocked, err := c.Post(ctx, "human", "missing record", "name", name)
		require.NoError(t, err)
		require.Len(t, blocked.Results, 1)
		require.Contains(t, blocked.Results[0].Error, "readiness")
		require.False(t, blocked.Results[0].Launched)
		err = c.Watch(ctx, name, 1, 20, func(apitypes.WatchLineJSON) {
			t.Error("watch leaked a message without a session claim")
		})
		require.ErrorContains(t, err, "recorded session")
		require.NoError(t, os.Rename(claim+".away", claim))
	}
	before, err := c.Budget(ctx)
	require.NoError(t, err)
	require.Len(t, before, 1)
	lines := make(chan apitypes.WatchLineJSON, 32)
	end := make(chan error, 1)
	go func() {
		end <- c.Watch(ctx, name, 1, 20, func(line apitypes.WatchLineJSON) {
			select {
			case lines <- line:
			case <-ctx.Done():
			}
		})
	}()
	prompt := f.Prompts[name]
	wait := func(want string, history bool) {
		t.Helper()
		for {
			select {
			case l := <-lines:
				for peer, token := range f.Prompts {
					if peer != name {
						require.NotContains(t, l.Text, token)
					}
				}
				if strings.Contains(l.Text, want) {
					require.Equal(t, history, l.History)
					return
				}
			case err := <-end:
				t.Fatalf("watch ended: %v", err)
			case <-ctx.Done():
				t.Fatalf("missing %s on %s", want, name)
			}
		}
	}
	wait("answer-again-"+prompt, true)
	if f.Phase == "second" {
		wait("reply-first-"+prompt, true)
	}
	// The ordinary channel follower runs independently of the watch.
	opened := make(chan struct{})
	content := make(chan string, 1)
	stream := make(chan error, 1)
	go func() {
		stream <- c.StreamOpened(ctx, func() { close(opened) }, func(m apitypes.MessageJSON) {
			if m.Sender == name && m.Kind == "content" {
				select {
				case content <- m.Text:
				case <-ctx.Done():
				}
			}
		})
	}()
	select {
	case <-opened:
	case err := <-stream:
		t.Fatalf("stream ended before delivery: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	afterReplay, err := c.Budget(ctx)
	require.NoError(t, err)
	require.Len(t, afterReplay, 1)
	require.Equal(t, before[0].ReadAt, afterReplay[0].ReadAt)
	rep, err := c.Post(ctx, "human", "restart-"+f.Phase+"-"+prompt, "name", name)
	require.NoError(t, err)
	require.Len(t, rep.Results, 1)
	require.Empty(t, rep.Results[0].Error)
	require.False(t, rep.Results[0].Launched)
	want := "reply-" + f.Phase + "-" + prompt
	wait(want, false)
	select {
	case text := <-content:
		require.Equal(t, want, text)
	case err := <-stream:
		t.Fatalf("stream ended before reply: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	wantLeft := 90.0
	if f.Phase == "second" {
		wantLeft -= 20
	}
	if name == "right" {
		wantLeft -= 5
	}
	require.Eventually(t, func() bool {
		b, err := c.Budget(ctx)
		return err == nil && len(b) == 1 && b[0].Account == "work" && b[0].State == "readable" &&
			b[0].ReadAt.After(before[0].ReadAt) &&
			b[0].FiveHour != nil && b[0].FiveHour.Left == wantLeft && b[0].Week != nil && b[0].Week.Left == 58
	}, 3*time.Second, 50*time.Millisecond)
	stop()
	require.NoError(t, <-end)
	<-stream
}
