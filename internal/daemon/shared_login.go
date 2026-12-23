package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// Keep the last authorized session labels, never credentials. A pane can
// disappear while its assigned work is still in the task store.
type sharedLogins struct {
	path   string
	labels map[string]string
	term   *tmux.Driver
	life   lifecycle
	tasks  *task.Service
	tell   func(string)
}

func (s *sharedLogins) load(ctx context.Context, dir string, profiles []core.Profile) error {
	s.path = filepath.Join(dir, "shared-logins.json")
	b, err := os.ReadFile(s.path)
	if err == nil {
		if err := json.Unmarshal(b, &s.labels); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	next := make(map[string]string)
	for _, p := range profiles {
		if p.LoginOwner != "" {
			next[p.Name] = sessionLabel(p)
		}
	}
	for name, label := range s.labels {
		if next[name] != label {
			if err := s.revoke(ctx, name, label); err != nil {
				return err
			}
		}
	}
	return s.save(next)
}

func (s *sharedLogins) save(next map[string]string) error {
	if !maps.Equal(next, s.labels) {
		if err := statefile.Write(s.path, next); err != nil {
			return err
		}
	}
	s.labels = next
	return nil
}

// Called under the profile file lock. Serialize withdrawal with a launch
// and replace the old profile before allowing another launch.
func (s *sharedLogins) change(ctx context.Context, p core.Profile, apply func() error) error {
	old := s.labels[p.Name]
	label := ""
	if p.LoginOwner != "" {
		label = sessionLabel(p)
	}
	if old == label {
		return apply()
	}
	return s.life.router.WithLaunchLock(p.Name, func() error {
		next := maps.Clone(s.labels)
		if old != "" {
			if err := s.revoke(ctx, p.Name, old); err != nil {
				return err
			}
			delete(next, p.Name)
		}
		if label != "" {
			next[p.Name] = label
		}
		if err := s.save(next); err != nil {
			return err
		}
		return apply()
	})
}

func (s *sharedLogins) revoke(ctx context.Context, name, label string) error {
	live, err := s.term.HasSession(ctx, name)
	if err != nil {
		return err
	}
	if live {
		got, err := s.term.SessionLabel(ctx, name)
		if err != nil {
			return err
		}
		// A different session may have taken the name. Never kill it.
		if got != label {
			return nil
		}
	}
	if err := s.life.plane.Kill(ctx, core.Profile{Name: name}); err != nil {
		return err
	}
	s.life.follow.Stop(name)
	if _, _, ok := s.life.reg.Lookup(name); ok {
		if err := s.life.reg.SetState(name, core.Stopped); err != nil {
			return err
		}
	}
	if err := s.tasks.PauseForLogin(name); err != nil {
		return fmt.Errorf("pause work for %q: %w", name, err)
	}
	s.tell(fmt.Sprintf("Shared login withdrawn for %s. The agent is stopped. Any assigned work is paused for operator review.", name))
	return nil
}
