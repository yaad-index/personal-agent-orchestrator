package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

func TestTagRemovalPausesWorkAfterGrantorEnds(t *testing.T) {
	for _, source := range []string{"profile", "user"} {
		t.Run(source, func(t *testing.T) {
			s := &task.Service{Store: &task.Store{Root: t.TempDir()}}
			e := &trigger.Engine{Store: &trigger.Store{Dir: t.TempDir()}}
			item := task.Task{ID: "t-20261121-183000-abcdef", Owner: "person:pat", Grantor: "agent:bee", GrantorUser: "pat", GrantorProfile: "writer", Tags: []string{"writer"}, Title: "report", Description: "write", Done: "posted", Status: task.Open}
			require.NoError(t, s.Store.Put(task.FolderOpen, item))
			tr := trigger.Trigger{Name: "weekly", Owner: item.Owner, Grantor: item.Grantor, GrantorUser: "pat", GrantorProfile: "writer", State: trigger.Active, Signal: trigger.Signal{Kind: trigger.SignalManual}, Task: trigger.Spec{Title: item.Title, Description: item.Description, Done: item.Done, Tags: item.Tags, Profile: "writer"}}
			require.NoError(t, e.Store.Put(tr))
			g := taskGrants{tasks: s, triggers: e, previous: &config.Config{People: []config.Person{{Name: "pat", Tags: item.Tags}}}}
			if source == "profile" {
				dir := t.TempDir()
				body := tempProfileYAML("/bin/true", "writer", "READY>", "claude-code")
				require.NoError(t, os.WriteFile(filepath.Join(dir, "writer.yaml"), []byte(body), 0600))
				profiles, err := (config.Loader{}).LoadDefinitions(dir)
				require.NoError(t, err)
				require.NoError(t, profiles.Err())
				g.previous = &config.Config{Profiles: profiles}
			}
			require.NoError(t, g.update(t.Context(), &config.Config{}))
			got, _, err := s.Store.Get(item.ID)
			require.NoError(t, err)
			require.Equal(t, task.Paused, got.Status)
			after, err := e.Store.Get(tr.Name)
			require.NoError(t, err)
			require.Equal(t, trigger.Paused, after.State)
		})
	}
}
