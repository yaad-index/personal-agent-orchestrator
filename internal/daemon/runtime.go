package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// nodeRuntime joins the adapter-configured control plane to the node's
// transcript followers. Both use the same profile selected by the router.
type nodeRuntime struct {
	nb nodeBackends
	*control.Plane
	output       core.SessionOutput
	reuse        func(context.Context, core.Profile) error
	sessions     func(context.Context) ([]string, error)
	layer        *comm.Layer
	skills       func(context.Context, core.Profile)
	loginNotices sync.Map // agent names already reported since their last successful launch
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
	if err := h.nb.checkProfile(p); err != nil {
		return fmt.Errorf("agent %q: %w", p.Name, err)
	}
	p, err := h.nb.resolveTranscript(p)
	if err != nil {
		return err
	}
	if err := checkAssignedHome(p, true); err != nil {
		return fmt.Errorf("agent %q: %w", p.Name, err)
	}
	if err := h.nb.Drivers().BindTranscript(p); err != nil {
		return fmt.Errorf("agent %q: %w", p.Name, err)
	}
	// Follow before launching: the transcript a fresh agent writes then arrives
	// whole (a file that appears after following began is read from its start),
	// instead of losing whatever the agent wrote before the follower caught up.
	h.output.Follow(p)
	if h.skills != nil {
		h.skills(ctx, p)
	}
	err = h.Plane.Launch(ctx, p)
	if err == nil {
		h.loginNotices.Delete(p.Name)
		return nil
	}
	// A scheduled launch may have no operator waiting for its return.
	// Keep local paths, login commands and terminal diagnostics off chat.
	if h.nb.Drivers().LoginIssue(p) != "" && h.ReleaseIfGone(ctx, p.Name) {
		h.output.Stop(p.Name)
		if _, sent := h.loginNotices.LoadOrStore(p.Name, true); sent {
			return h.nb.Drivers().LaunchError(p, err)
		}
		text := fmt.Sprintf("Agent %q is stopped. Its configured login needs attention. Check Sign-in help on the Agents page before retrying.", p.Name)
		if _, nerr := h.layer.NotifyOperators(ctx, core.Message{Sender: "pao", Text: text}); nerr != nil {
			h.loginNotices.Delete(p.Name)
			slog.Warn("could not tell the operator about a login problem", "agent", p.Name, "error", nerr)
		}
	} else if re, ok := control.AsReadinessError(err); ok {
		text := fmt.Sprintf("agent %q is not ready after %s. Its terminal pane:\n%s", p.Name, re.Timeout, re.Pane())
		if _, nerr := h.layer.NotifyAgent(ctx, p.Name, core.Message{Sender: "pao", Text: text}); nerr != nil {
			slog.Error("could not show the operator the pane", "agent", p.Name, "error", nerr)
		}
	}
	return h.nb.Drivers().LaunchError(p, err)
}
