package daemon

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/notice"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// The keys of the notices the daemon raises. A key ending in ":" is a prefix,
// completed by what the notice is about.
const (
	noticeLaunchProfiles = "profiles"
	noticeLaunchProfile  = "profile:"
	noticeTemplates      = "templates"
	noticeSkillsSource   = "skills-source"
	noticeAgentSkills    = "agent-skills:"
	noticeConfig         = "config"
	noticeEgress         = "egress"
	noticeUnconfined     = "unconfined:"
	noticeAgentToken     = "agent-token:"
)

// noticesAPI serves the operator's notices. Reading them first runs probe,
// which looks again for the conditions that are found by looking.
type noticesAPI struct {
	store *notice.Store
	probe func()
}

var _ local.NoticesAPI = noticesAPI{}

func (a noticesAPI) Notices(context.Context) ([]local.NoticeJSON, error) {
	if a.probe != nil {
		a.probe()
	}
	out := []local.NoticeJSON{}
	for _, n := range a.store.List() {
		out = append(out, local.NoticeJSON{Key: n.Key, Text: n.Text, Since: n.Since, Rev: n.Rev})
	}
	return out, nil
}

func (a noticesAPI) DismissNotice(_ context.Context, key string, rev uint64) error {
	switch err := a.store.Dismiss(key, rev); {
	case errors.Is(err, notice.ErrNotFound):
		return fmt.Errorf("notice %q: %w", key, local.ErrNotFound)
	case errors.Is(err, notice.ErrChanged):
		return fmt.Errorf("notice %q: %w", key, local.ErrNoticeChanged)
	}
	return nil
}

// probeEvery is the least time between two looks of the notice probe: each
// open management page lists the notices on its own refresh, and a look loads
// the configuration from disk.
const probeEvery = 10 * time.Second

// noticeProbeEvery is the probe's interval an option sets: zero is
// probeEvery, and a negative one is none.
func noticeProbeEvery(d time.Duration) time.Duration {
	switch {
	case d == 0:
		return probeEvery
	case d < 0:
		return 0
	}
	return d
}

// atMostEvery runs f when it was last run at least every ago, by now.
func atMostEvery(every time.Duration, now func() time.Time, f func()) func() {
	var (
		mu   sync.Mutex
		last time.Time
	)
	return func() {
		mu.Lock()
		defer mu.Unlock()
		if t := now(); last.IsZero() || t.Sub(last) >= every {
			last = t
			f()
		}
	}
}

// noteLaunchProfiles raises a notice for each profile file a load of the profiles left
// out, keyed by its path under dir, and clears those for files that load now.
// When the profiles could not be read at all, that is the notice, and what is
// known of each file is kept.
func noteLaunchProfiles(s *notice.Store, dir string, set *launch.Set, err error) {
	if err != nil {
		s.Raise(noticeLaunchProfiles, fmt.Sprintf("The profiles could not be read, so no temporary agent or task one-off can be spawned: %v", err))
		return
	}
	s.Clear(noticeLaunchProfiles)
	current := map[string]string{}
	for _, f := range set.Failed() {
		file := f.Path
		if rel, err := filepath.Rel(dir, file); err == nil {
			file = rel
		}
		why := strings.TrimPrefix(f.Err.Error(), f.Path+": ")
		current[noticeLaunchProfile+file] = fmt.Sprintf("Profile file %s is left out, so nothing spawns from it and a task only it could serve waits: %s", file, why)
	}
	s.Sync(noticeLaunchProfile, current)
}

// noticeProbe looks again for the conditions found by looking: the profiles
// load (through profiles, which notes what it finds), the templates load, the
// node's skills source reads, and the configuration on disk would start pao
// again, each by the configuration in effect at that look. A nil profiles or
// restartCheck, and an unset directory, is not looked at.
func (nb nodeBackends) noticeProbe(s *notice.Store, orch orchestrator, profiles func() (*launch.Set, error), restartCheck func() error) func() {
	return func() {
		o := orch()
		if profiles != nil {
			_, _ = profiles()
		}
		if o.ProfilesDir != "" {
			if _, err := nb.LoadTemplates(o.ProfilesDir); err != nil {
				s.Raise(noticeTemplates, fmt.Sprintf("The templates do not load, so no agent file can be created or saved: %v", err))
			} else {
				s.Clear(noticeTemplates)
			}
		}
		if o.Skills == "" {
			s.Clear(noticeSkillsSource)
		} else if _, err := skills.Load(o.Skills); err != nil {
			s.Raise(noticeSkillsSource, fmt.Sprintf("The node's skills source does not read, so no agent's skills from it are delivered or kept current, and a profile whose tags carry skills is left out: %v", err))
		} else {
			s.Clear(noticeSkillsSource)
		}
		if restartCheck != nil {
			if err := restartCheck(); err != nil {
				why := strings.TrimPrefix(err.Error(), "pao would not start: ")
				s.Raise(noticeConfig, fmt.Sprintf("The configuration on disk would not start pao: it runs as it is, but would not come back after a restart: %s", why))
			} else {
				s.Clear(noticeConfig)
			}
		}
	}
}
