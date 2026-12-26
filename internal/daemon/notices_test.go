package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/notice"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

func noticeKeys(ns []local.NoticeJSON) []string {
	out := []string{}
	for _, n := range ns {
		out = append(out, n.Key)
	}
	return out
}

func TestALaunchProfileThatFailsToLoadIsANoticeUntilItIsFixed(t *testing.T) {
	var rdir, script string
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, s string, cfg *config.Config) {
		rdir, script = filepath.Join(dir, "profiles"), s
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "broken.yaml"), []byte("backend: claude-code\nstartup: {command: oops}\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "other.yaml"), []byte("backend: claude-code\nstartup: {command: ' {bad}'}\n"), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
	}, func(o *Options) { o.NoticeProbe = -1 })
	ctx := context.Background()

	got, err := n.client.Notices(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{noticeEgress, "profile:broken.yaml", "profile:other.yaml"}, noticeKeys(got), "a test node runs its agents unconfined, which is a notice too")
	assert.Contains(t, got[0].Text, "Every agent of this node runs outside the sandbox")
	require.NoError(t, n.client.DismissNotice(ctx, noticeEgress, got[0].Rev))

	got, err = n.client.Notices(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"profile:broken.yaml", "profile:other.yaml"}, noticeKeys(got), "each failing file is a notice of its own")
	assert.Contains(t, got[0].Text, "broken.yaml")
	assert.Contains(t, got[0].Text, "nothing spawns from it")
	assert.NotContains(t, got[0].Text, rdir, "named under the profiles directory")
	assert.Contains(t, got[1].Text, `unknown placeholder {bad}`, "the reason is given")

	require.NoError(t, n.client.DismissNotice(ctx, "profile:other.yaml", got[1].Rev))
	got, err = n.client.Notices(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"profile:broken.yaml"}, noticeKeys(got), "dismissing one leaves the other")
	assert.ErrorContains(t, n.client.DismissNotice(ctx, "profile:nope.yaml", 1), "404")

	require.NoError(t, os.WriteFile(filepath.Join(rdir, "broken.yaml"), []byte(tempProfileYAML(script, "broken", "READY>", "claude-code")), 0o600))
	got, err = n.client.Notices(ctx)
	require.NoError(t, err)
	assert.Empty(t, got, "a fixed profile's notice is gone; the dismissed one stays hidden")

	require.NoError(t, os.WriteFile(filepath.Join(rdir, "other.yaml"), []byte("backend: claude-code\nstartup: {command: other}\n"), 0o600))
	got, err = n.client.Notices(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"profile:other.yaml"}, noticeKeys(got), "a dismissed notice shows again when its reason changes")
}

func TestAProfilesDirectoryThatDoesNotReadIsANoticeAndKeepsWhatWasKnown(t *testing.T) {
	s := notice.New(nil)
	s.Raise("profile:a.yaml", "a")
	noteLaunchProfiles(s, "/r", nil, errors.New("permission denied"))
	got := s.List()
	require.Len(t, got, 2)
	assert.Equal(t, "profile:a.yaml", got[0].Key)
	assert.Equal(t, noticeLaunchProfiles, got[1].Key)
	assert.Contains(t, got[1].Text, "permission denied")

	set, err := launch.LoadDir(t.TempDir())
	require.NoError(t, err)
	noteLaunchProfiles(s, "/r", set, nil)
	assert.Empty(t, s.List(), "every profile loads again")
}

func TestTheProbeFindsTemplatesSkillsAndConfigurationThatDoNotLoad(t *testing.T) {
	templates, src := t.TempDir(), t.TempDir()
	s := notice.New(nil)
	index := filepath.Join(src, skills.IndexFile)
	require.NoError(t, os.WriteFile(index, []byte("skills: []\n"), 0o600))
	var restart error
	probe := compiledBackends().noticeProbe(s, fixed(config.Orchestrator{ProfilesDir: templates, Skills: src}), nil, func() error { return restart })

	probe()
	assert.Empty(t, s.List(), "all well")

	require.NoError(t, os.WriteFile(filepath.Join(templates, "Bad Name.yaml"), []byte("backend: x\n"), 0o600))
	require.NoError(t, os.WriteFile(index, []byte(": not yaml ["), 0o600))
	restart = errors.New("pao would not start: pao.yaml: bad listen")
	probe()
	got := map[string]string{}
	for _, n := range s.List() {
		got[n.Key] = n.Text
	}
	require.Len(t, got, 3)
	assert.Contains(t, got[noticeTemplates], "Bad Name.yaml")
	assert.Contains(t, got[noticeSkillsSource], "skills source does not read")
	assert.Contains(t, got[noticeConfig], "would not come back after a restart: pao.yaml: bad listen")

	require.NoError(t, os.Remove(filepath.Join(templates, "Bad Name.yaml")))
	require.NoError(t, os.WriteFile(index, []byte("skills: []\n"), 0o600))
	restart = nil
	probe()
	assert.Empty(t, s.List(), "each clears once fixed")
}

func TestAnAgentsSkillProblemIsANoticeWhileItHolds(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	d, _ := deliverer(o, sourced{})
	d.notices = notice.New(nil)
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()

	d.atStart(context.Background(), p)
	got := d.notices.List()
	require.Len(t, got, 1)
	assert.Equal(t, noticeAgentSkills+"a", got[0].Key)
	assert.Contains(t, got[0].Text, `agent "a": its tags carry skills in no source it looks in, so they were not delivered: lights`)

	p.Tags = []string{"a"}
	d.atStart(context.Background(), p)
	assert.Empty(t, d.notices.List(), "gone once the agent carries no missing skill")

	p.Tags = []string{"books"}
	d.atStart(context.Background(), p)
	require.Len(t, d.notices.List(), 1)
	d.forget("a")
	assert.Empty(t, d.notices.List(), "an agent forgotten takes its notice with it")
}

func TestTheNoticeProbeLooksAtMostOnceInItsInterval(t *testing.T) {
	now := time.Unix(0, 0)
	n := 0
	probe := atMostEvery(10*time.Second, func() time.Time { return now }, func() { n++ })
	probe()
	probe()
	assert.Equal(t, 1, n)
	now = now.Add(9 * time.Second)
	probe()
	assert.Equal(t, 1, n)
	now = now.Add(time.Second)
	probe()
	assert.Equal(t, 2, n)
}

func TestTheProbeLooksAtTheSkillsSourceInEffect(t *testing.T) {
	good, bad := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(good, skills.IndexFile), []byte("skills: []\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(bad, skills.IndexFile), []byte(": not yaml ["), 0o600))
	s := notice.New(nil)
	in := config.Orchestrator{Skills: good}
	probe := compiledBackends().noticeProbe(s, func() config.Orchestrator { return in }, nil, nil)

	probe()
	assert.Empty(t, s.List())
	in.Skills = bad
	probe()
	require.Len(t, s.List(), 1, "a reload that moves the source to one that does not read raises it")
	assert.Equal(t, noticeSkillsSource, s.List()[0].Key)
	in.Skills = good
	probe()
	assert.Empty(t, s.List(), "and moving it back clears it")
	in.Skills = bad
	probe()
	require.Len(t, s.List(), 1)
	in.Skills = ""
	probe()
	assert.Empty(t, s.List(), "a node with no skills source has no source that fails to read")
}

// TestANodeThatCannotSandboxSaysSoAndNamesEachAgentSetUnconfined pins the
// standing notices of the sandbox: the node's, saying it starts only an agent
// set unconfined, and one for each agent that is.
func TestANodeThatCannotSandboxSaysSoAndNamesEachAgentSetUnconfined(t *testing.T) {
	n := startNodeWith(t, map[string]string{"loose": "", "careful": ""}, func(dir, script string, cfg *config.Config) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(goodProfileYAML("fake"), "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		for i := range cfg.Profiles {
			cfg.Profiles[i].Unconfined = cfg.Profiles[i].Name == "loose"
		}
	}, func(o *Options) { o.NoticeProbe, o.Unsandboxed = -1, false })
	ctx := context.Background()
	require.NoError(t, n.client.AgentAction(ctx, "loose", "start"))
	assert.ErrorContains(t, n.client.AgentAction(ctx, "careful", "start"), "this node cannot sandbox it", "an agent on defaults is not started")
	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "")
	assert.ErrorContains(t, err, "this node cannot sandbox it", "nor a temporary agent")

	got, err := n.client.Notices(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{noticeEgress, noticeUnconfined + "loose"}, noticeKeys(got))
	assert.Contains(t, got[0].Text, "starts only a configured agent whose own file sets unconfined: true")
	assert.Contains(t, got[0].Text, "no pao binary to confine with", "and says why it cannot")
	assert.Contains(t, got[1].Text, "Agent loose runs outside the sandbox")
}
