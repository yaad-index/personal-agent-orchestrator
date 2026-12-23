//go:build linux && contract && spike

package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Only the synthetic launch paths and expected prompts cross the process
// boundary. Each daemon must recover the transcript ID from disk.
type NativeRestart struct {
	State, Socket, Home, Phase string
	Profiles                   []core.Profile
	Events, Prompts            map[string]string
}

func checkNativeRestart(t *testing.T, socket, home string, profiles []core.Profile, readers map[string]*launchReader, prompts map[string]string) {
	t.Helper()
	f := NativeRestart{State: t.TempDir(), Socket: socket, Home: home, Profiles: profiles, Events: map[string]string{}, Prompts: prompts}
	for name, r := range readers {
		f.Events[name] = r.events
	}
	bin, err := os.Executable()
	require.NoError(t, err)
	panes := func() string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "tmux", "-L", socket, "list-panes", "-a", "-F", "#{session_name} #{pane_id} #{pane_pid}").Output()
		require.NoError(t, err)
		require.Contains(t, string(out), "pao-left ")
		require.Contains(t, string(out), "pao-right ")
		return string(out)
	}
	before := panes()
	for _, phase := range []string{"first", "second", "reject"} {
		f.Phase = phase
		data, err := json.Marshal(f)
		require.NoError(t, err)
		cmd := exec.CommandContext(t.Context(), bin, "-test.timeout=22s", "-test.run=^TestNativeRestartProcess$")
		cmd.Stdin = bytes.NewReader(data)
		cmd.Env = []string{"PAO_NATIVE_RESTART=1", "HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "GORACE=atexit_sleep_ms=0"}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s: %s", phase, out)
		require.Contains(t, string(out), "native restart verified")
		require.Equal(t, before, panes())
	}
}

// Supply the paths normally chosen by launch preparation. The daemon
// resolves the same profile key for readiness, following and watch.
func (f NativeRestart) Driver() backend.Adapter {
	d := &nativeTrial{home: f.Home, byPath: map[string]*launchReader{}}
	for _, p := range f.Profiles {
		d.byPath[p.Transcript.Path] = &launchReader{events: f.Events[p.Name], nativeHome: "/home/test/.codex", cwd: p.Workdir}
	}
	return d
}

type nativeTrial struct {
	Adapter
	home   string
	byPath map[string]*launchReader
}

func (d *nativeTrial) Ready(p core.Profile, _ backend.Launch) bool {
	_, err := (nativeTrialReader{trial: d}).LocateTranscript(p.Transcript.Path)
	return err == nil
}

func (d *nativeTrial) TranscriptReader() core.TranscriptReader {
	return nativeTrialReader{trial: d}
}

type nativeTrialReader struct {
	Reader
	trial *nativeTrial
}

func (r nativeTrialReader) LocateTranscript(path string) (string, error) {
	launch := r.trial.byPath[path]
	if launch == nil {
		return "", errors.New("unknown profile")
	}
	return launch.LocateTranscript(r.trial.home)
}
