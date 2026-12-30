package operational

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func entries(t *testing.T, f Folders, person string) []Entry {
	t.Helper()
	log, err := f.Log(person)
	require.NoError(t, err)
	var out []Entry
	require.NoError(t, log.Locked(func() error {
		files, err := log.Files()
		if err != nil {
			return err
		}
		for _, p := range files {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
				var e Entry
				if err := json.Unmarshal([]byte(line), &e); err != nil {
					return err
				}
				out = append(out, e)
			}
		}
		return nil
	}))
	return out
}

func TestANoticeIsOneJSONLineWithWhatItIsAbout(t *testing.T) {
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	f := Folders{Root: t.TempDir(), Now: func() time.Time { return at }}
	n := core.NewNotice(core.NoticeTaskFailed)
	n.Task, n.Title, n.Agent, n.Owner = "t-1", "Weekly report", "bee", "operator"
	require.NoError(t, f.Write("alice", core.Message{Text: "[pao] Task t-1 (Weekly report): failed.", Notice: n}))
	b, err := os.ReadFile(filepath.Join(f.Root, "alice", NoticesFile))
	require.NoError(t, err)
	assert.Equal(t, `{"time":"2026-12-30T09:00:00Z","level":"error","kind":"task-failed","task":"t-1","title":"Weekly report","agent":"bee","owner":"operator","text":"[pao] Task t-1 (Weekly report): failed."}`+"\n", string(b),
		"the text exactly as chat shows it, label included")

	r := core.NewNotice(core.NoticeReminder)
	r.Trigger = "stretch"
	require.NoError(t, f.Write("alice", core.Message{Label: "[pao]", Text: "Reminder (stretch): stand up", Notice: r}))
	got := entries(t, f, "alice")
	require.Len(t, got, 2)
	assert.Equal(t, Entry{Time: at, Level: core.NoticeWarn, Kind: "reminder", Trigger: "stretch", Text: "[pao] Reminder (stretch): stand up"}, got[1], "a label set apart is written before the text")
}

func TestAFolderIsMadeForAPersonReadableByPaoAlone(t *testing.T) {
	f := Folders{Root: filepath.Join(t.TempDir(), "operational")}
	require.NoError(t, f.Ensure("alice"))
	info, err := os.Stat(filepath.Join(f.Root, "alice"))
	require.NoError(t, err)
	assert.True(t, info.IsDir())
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	require.NoError(t, f.Write("bob", core.Message{Text: "x"}), "a first notice makes the folder too")
	info, err = os.Stat(filepath.Join(f.Root, "bob", NoticesFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	assert.Equal(t, "node", entries(t, f, "bob")[0].Kind, "a message with no notice is a node notice")
}

func TestANameThatIsNotOneSegmentHasNoFolder(t *testing.T) {
	f := Folders{Root: t.TempDir()}
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "../x"} {
		assert.Error(t, f.Write(bad, core.Message{Text: "x"}), "%q", bad)
	}
}

// The log rotates at the node's limits and keeps their count, across a
// restart: a new Folders over the same root carries on.
func TestTheNoticesRotateAtTheLimitAndKeepTheCountAcrossARestart(t *testing.T) {
	root := t.TempDir()
	write := func(i int) {
		f := Folders{Root: root, MaxSize: 300, Keep: 2} // a new process each time
		require.NoError(t, f.Write("alice", core.Message{Text: strings.Repeat("x", 100) + string(rune('a'+i)), Notice: core.NewNotice(core.NoticeTaskDone)}))
	}
	for i := range 12 {
		write(i)
	}
	dir := filepath.Join(root, "alice")
	for _, name := range []string{NoticesFile, NoticesFile + ".1", NoticesFile + ".2"} {
		info, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err, name)
		assert.LessOrEqual(t, info.Size(), int64(300), name)
	}
	assert.NoFileExists(t, filepath.Join(dir, NoticesFile+".3"), "no more than the kept count")
	got := entries(t, Folders{Root: root, MaxSize: 300, Keep: 2}, "alice")
	require.NotEmpty(t, got)
	assert.True(t, strings.HasSuffix(got[len(got)-1].Text, "l"), "the newest last")
	for i := 1; i < len(got); i++ {
		assert.Less(t, got[i-1].Text[100], got[i].Text[100], "in order, oldest first, none lost between the kept files")
	}
}
