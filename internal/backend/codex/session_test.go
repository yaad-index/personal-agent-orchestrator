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
