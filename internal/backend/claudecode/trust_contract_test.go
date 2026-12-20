//go:build contract

package claudecode

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// keyLog is a terminal that records every key and paste sent through it.
type keyLog struct {
	control.Terminal
	mu     sync.Mutex
	keys   []string
	pastes int
}

func (k *keyLog) SendKeys(ctx context.Context, agent string, keys ...string) error {
	k.mu.Lock()
	k.keys = append(k.keys, keys...)
	k.mu.Unlock()
	return k.Terminal.SendKeys(ctx, agent, keys...)
}

func (k *keyLog) Paste(ctx context.Context, agent, text string) error {
	k.mu.Lock()
	k.pastes++
	k.mu.Unlock()
	return k.Terminal.Paste(ctx, agent, text)
}

// TestContractTrustQuestion starts the real Claude Code CLI in fresh working
// directories it has never been told to trust, through pao's own control plane
// and the adapter's prompts, and checks each start shows the trust question,
// has it answered with yes and reaches the ready prompt. Nothing is typed but
// the answer, so no model call is made; Claude Code records the trust for each
// directory in the user's state as it would for any start.
//
//	go test -tags contract -run TestContractTrustQuestion ./internal/backend/claudecode
//
// A failure here means a Claude Code upgrade changed the question: fix the
// adapter's prompts before the upgrade reaches an agent.
func TestContractTrustQuestion(t *testing.T) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude CLI not installed")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	socket := fmt.Sprintf("pao-trust-contract-%d", os.Getpid())
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() })

	runs := 5
	for i := range runs {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			term := &keyLog{Terminal: tmux.New(tmux.WithSocket(socket))}
			plane := control.New(term, control.WithPrompts(func(p core.Profile) []control.Prompt {
				var out []control.Prompt
				for _, q := range (Adapter{}).Prompts(p) {
					out = append(out, control.Prompt{About: q.About, Pattern: q.Pattern, Keys: q.Keys, Tries: q.Tries})
				}
				return out
			}))
			prof := core.Profile{
				Name:        fmt.Sprintf("trust%d", i),
				Workdir:     dir,
				Provisioned: true,
				Startup: core.Startup{
					Command:      bin,
					ReadyPattern: `for shortcuts|bypass permissions|Try "`,
					ReadyTimeout: time.Minute,
				},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			t.Cleanup(func() { _ = plane.Kill(context.Background(), prof) })

			err = plane.Launch(ctx, prof)
			if re, ok := control.AsReadinessError(err); ok {
				t.Logf("pane:\n%s", re.Pane())
			}
			require.NoError(t, err)

			pane, err := term.Capture(ctx, prof.Name)
			require.NoError(t, err)
			assert.NotContains(t, strings.ToLower(pane), "trust this folder?", "the question is gone")
			term.mu.Lock()
			defer term.mu.Unlock()
			t.Logf("keys sent: %v", term.keys)
			require.NotEmpty(t, term.keys, "the question was shown and answered")
			assert.Equal(t, "Enter", term.keys[len(term.keys)-1], "answered by confirming")
			assert.Contains(t, term.keys, "Down", "moved from No, where the cursor starts, to Yes")
			for _, k := range term.keys {
				assert.Contains(t, []string{"Down", "Enter"}, k, "nothing typed but the answer")
			}
			assert.Zero(t, term.pastes, "nothing pasted: no model call")
		})
	}
}
