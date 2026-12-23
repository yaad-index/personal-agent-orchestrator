package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// nodeRuntime joins the adapter-configured control plane to the node's
// transcript followers. Both use the same profile selected by the router.
type nodeRuntime struct {
	*control.Plane
	output   core.SessionOutput
	reuse    func(context.Context, core.Profile) error
	sessions func(context.Context) ([]string, error)
	layer    *comm.Layer
	skills   func(context.Context, core.Profile)
}

func (h *nodeRuntime) Output() core.SessionOutput { return h.output }

func (h *nodeRuntime) Sessions(ctx context.Context) ([]string, error) {
	return h.sessions(ctx)
}

// A fresh launch may create the two assigned components under the node's
// state directory. A surviving pane must still have its private home.
// Check the parent first so a replaced homes link cannot redirect mkdir.
func checkAssignedHome(p core.Profile, create bool) error {
	if !p.AssignedHome {
		return nil
	}
	for _, path := range []string{filepath.Dir(p.Workdir), p.Workdir} {
		if create {
			if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
				return err
			}
		}
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !fi.IsDir() || fi.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("expected a private agent directory at %q", path)
		}
	}
	return nil
}

// Launch attaches output before starting the process. Adoption calls Follow
// directly, so it neither writes skills nor runs the startup command again.
func (h *nodeRuntime) Launch(ctx context.Context, p core.Profile) error {
	if h.reuse != nil {
		if err := h.reuse(ctx, p); err != nil {
			return err
		}
	}
	if err := checkProfile(p); err != nil {
		return fmt.Errorf("agent %q: %w", p.Name, err)
	}
	if err := checkAssignedHome(p, true); err != nil {
		return fmt.Errorf("agent %q: %w", p.Name, err)
	}
	if err := builtin.Table().BindTranscript(p); err != nil {
		return fmt.Errorf("agent %q: %w", p.Name, err)
	}
	// Follow before launching: the transcript a fresh agent writes then arrives
	// whole (a file that appears after following began is read from its start),
	// instead of losing whatever the agent wrote before the follower caught up.
	h.output.Follow(p)
	if h.skills != nil {
		h.skills(ctx, p)
	}
	err := h.Plane.Launch(ctx, p)
	if err == nil {
		return nil
	}
	if re, ok := control.AsReadinessError(err); ok {
		text := fmt.Sprintf("agent %q is not ready after %s. Its terminal pane:\n%s", p.Name, re.Timeout, re.Pane())
		if _, nerr := h.layer.NotifyAgent(ctx, p.Name, core.Message{Sender: "pao", Text: text}); nerr != nil {
			slog.Error("could not show the operator the pane", "agent", p.Name, "error", nerr)
		}
	}
	return builtin.Table().LaunchError(p, err)
}
