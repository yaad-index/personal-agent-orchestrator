package egress

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// SharedLogins withdraws the shared logins an agent file once gave a session
// (ADR-0146 point 6): a session still running under one is stopped when pao
// starts, and its work paused for the operator. The record holds labels, not
// credentials, and is emptied once each is withdrawn.
type SharedLogins struct {
	path        string
	labels      map[string]string
	Term        *tmux.Driver
	StopSession func(context.Context, string) error
	Tasks       *task.Service
	Tell        func(string)
}

// Load withdraws every shared login recorded in dir.
func (s *SharedLogins) Load(ctx context.Context, dir string) error {
	s.path = filepath.Join(dir, "shared-logins.json")
	b, err := os.ReadFile(s.path)
	if err == nil {
		if err := json.Unmarshal(b, &s.labels); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if len(s.labels) == 0 {
		return nil
	}
	for name, label := range s.labels {
		if err := s.revoke(ctx, name, label); err != nil {
			return err
		}
	}
	s.labels = map[string]string{}
	return statefile.Write(s.path, s.labels)
}

func (s *SharedLogins) revoke(ctx context.Context, name, label string) error {
	live, err := s.Term.HasSession(ctx, name)
	if err != nil {
		return err
	}
	if live {
		got, err := s.Term.SessionLabel(ctx, name)
		if err != nil {
			return err
		}
		// A different session may have taken the name. Never kill it.
		if got != label {
			return nil
		}
	}
	if err := s.StopSession(ctx, name); err != nil {
		return err
	}
	if err := s.Tasks.PauseForLogin(name); err != nil {
		return fmt.Errorf("pause work for %q: %w", name, err)
	}
	s.Tell(fmt.Sprintf("Shared login withdrawn for %s. The agent is stopped. Any assigned work is paused for operator review.", name))
	return nil
}
