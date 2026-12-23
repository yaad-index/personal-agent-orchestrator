package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBindSession(t *testing.T) {
	const id = "0194f308-24e8-78a1-9522-05d06fbb76d1"
	const native = "/home/test/.codex"
	const rel = "sessions/2026/12/23/rollout-now-" + id + ".jsonl"
	const event = `{"session_id":"` + id + `","cwd":"/work","transcript_path":"` + native + "/" + rel + `"}`
	bind := func(data string) (sessionReader, error) {
		return bindSession([]byte(data), native, "/work")
	}
	_, err := bind(`{"transcript_path":null}`)
	require.ErrorIs(t, err, os.ErrNotExist)
	for _, bad := range []string{
		event + event, event + "]", event + "{",
		strings.Replace(event, "/work", "/peer", 1),
		strings.Replace(event, id, "*", 1),
		strings.Replace(event, id, "1194f308-24e8-78a1-9522-05d06fbb76d1", 1),
		strings.Replace(event, native, native+"2", 1),
		strings.Replace(event, "sessions/", "sessions/../", 1),
		strings.Replace(event, "sessions/", "archived_sessions/", 1),
	} {
		_, err := bind(bad)
		require.Error(t, err)
	}
	r, err := bind(`{"transcript_path":null}` + event + "{}")
	require.NoError(t, err)
	home := t.TempDir()
	path := filepath.Join(home, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	_, err = r.LocateTranscript(home)
	require.ErrorIs(t, err, os.ErrNotExist)
	const meta = `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"/work","source":%s}}`
	header := fmt.Sprintf(meta, `"cli"`)
	write := func(line string) {
		require.NoError(t, os.WriteFile(path, []byte(line), 0600))
	}
	write(header)
	_, err = r.LocateTranscript(home)
	require.ErrorIs(t, err, os.ErrNotExist)
	for _, bad := range []string{
		strings.Replace(header, "/work", "/peer", 1),
		strings.Replace(header, id, "1194f308-24e8-78a1-9522-05d06fbb76d1", 1),
		fmt.Sprintf(meta, `{"subagent":"review"}`),
	} {
		write(bad + "\n")
		_, err = r.LocateTranscript(home)
		require.Error(t, err)
	}
	write(header + "\n")
	// A later file in the same cwd must never steal the binding.
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(path), "rollout-later-"+id+".jsonl"), []byte(header+"\n"), 0600))
	got, err := r.LocateTranscript(home)
	require.NoError(t, err)
	require.Equal(t, path, got)
	copyPath := path + ".copy"
	require.NoError(t, os.Rename(path, copyPath))
	require.NoError(t, os.Symlink(copyPath, path))
	_, err = r.LocateTranscript(home)
	require.Error(t, err)
}

func TestLaunchReader(t *testing.T) {
	home := t.TempDir()
	events := filepath.Join(t.TempDir(), "events")
	fresh := func() *launchReader {
		return &launchReader{events: events, nativeHome: "/native", cwd: "/work"}
	}
	write := func(data string) {
		require.NoError(t, os.WriteFile(events, []byte(data), 0600))
	}
	rollout := func(id string) (string, string) {
		rel := "sessions/rollout-now-" + id + ".jsonl"
		path := filepath.Join(home, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		meta := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":"/work","source":"cli"}}`, id)
		require.NoError(t, os.WriteFile(path, []byte(meta+"\n"), 0600))
		return path, fmt.Sprintf(`{"session_id":%q,"cwd":"/work","transcript_path":%q}`, id, "/native/"+rel)
	}
	first, event := rollout("0194f308-24e8-78a1-9522-05d06fbb76d1")
	_, other := rollout("1194f308-24e8-78a1-9522-05d06fbb76d1")
	write("")
	r := fresh()
	r.newLaunch = true
	_, err := r.LocateTranscript(home)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoFileExists(t, events+".claim")
	write(event)
	_, err = fresh().LocateTranscript(home)
	require.Error(t, err, "replay must never create a missing claim")
	require.NoFileExists(t, events+".claim")
	for _, reader := range []*launchReader{r, fresh()} {
		got, err := reader.LocateTranscript(home)
		require.NoError(t, err)
		require.Equal(t, first, got)
	}
	// A second claimant cannot replace the first selection even if it
	// verifies another valid rollout for the same working directory.
	write(other)
	competing := fresh()
	competing.newLaunch = true
	_, err = competing.LocateTranscript(home)
	require.ErrorContains(t, err, "no longer matches")
	// Valid JSON with trailing whitespace isolates the size check from
	// decode failures or a different session identity.
	atLimit := event + strings.Repeat(" ", (1<<20)-len(event))
	write(atLimit + " ")
	_, err = fresh().LocateTranscript(home)
	require.ErrorContains(t, err, "within limit")
	write(atLimit)
	got, err := fresh().LocateTranscript(home)
	require.NoError(t, err)
	require.Equal(t, first, got)
	write(event)
	require.NoError(t, os.Rename(events+".claim", events+".away"))
	_, err = r.LocateTranscript(home)
	require.Error(t, err)
	require.NoFileExists(t, events+".claim")
	require.NoError(t, os.Rename(events+".away", events+".claim"))
	otherHome := t.TempDir()
	otherPath := filepath.Join(otherHome, "sessions", filepath.Base(first))
	require.NoError(t, os.Mkdir(filepath.Dir(otherPath), 0700))
	content, err := os.ReadFile(first)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(otherPath, content, 0600))
	for _, reader := range []*launchReader{r, fresh()} {
		_, err := reader.LocateTranscript(otherHome)
		require.Error(t, err)
	}
	for _, bad := range []string{other, event + other} {
		write(bad)
		for _, reader := range []*launchReader{r, fresh()} {
			_, err := reader.LocateTranscript(home)
			require.Error(t, err)
		}
	}
	require.NoError(t, os.Rename(events, events+".old"))
	write(event)
	_, err = r.LocateTranscript(home)
	require.Error(t, err)
	require.NoError(t, os.Chmod(events, 0644))
	_, err = fresh().LocateTranscript(home)
	require.Error(t, err)
	require.NoError(t, os.Chmod(events, 0600))
	require.NoError(t, os.WriteFile(events+".claim", nil, 0600))
	_, err = fresh().LocateTranscript(home)
	require.Error(t, err)
}
