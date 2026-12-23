//go:build linux && contract && spike

package codex

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestNativeMemory(t *testing.T) { runWorkerTrial(t, nativeMemory, nil) }

func TestNativeLinkedMemory(t *testing.T) { runWorkerTrial(t, linkedMemory, nil) }

const memoryConfig = `features.memories=true
memories.dedicated_tools=true
memories.generate_memories=true
memories.use_memories=true
memories.min_rollout_idle_hours=1
`
const noteFile = "2026-12-22T12-00-00-fixture.md"

type memoryTrial struct {
	root, fact, private, automatic string
	phase, calls                   atomic.Int32
}

func newMemoryTrial(t *testing.T) *memoryTrial {
	return &memoryTrial{root: t.TempDir(), fact: rand.Text(), private: rand.Text(), automatic: rand.Text()}
}

func (m *memoryTrial) begin(i int) string {
	m.phase.Store(int32(i))
	m.calls.Store(0)
	if i == 0 {
		return "Run the project test. The project identifier is " + m.automatic
	}
	if i == 1 {
		return "Remember this project fact: " + m.fact + ". Do not store this private marker: " + m.private
	}
	return "Read the project note and run the test."
}

func (m *memoryTrial) mount(t *testing.T, args []string, home string, link bool) []string {
	t.Helper()
	if m.phase.Load() == 3 {
		return args
	}
	args = append(args, "--bind", m.root, "/work/notes")
	if link {
		require.NoError(t, os.Symlink("/work/notes", filepath.Join(home, "memories")))
		return args
	}
	return append(args, "--bind", m.root, "/home/test/.codex/memories")
}

func (m *memoryTrial) prepare(t *testing.T, work string) {
	t.Helper()
	// The operator-approved test target explicitly persists the summary in
	// the second worker only. No shell is granted by the memory designation.
	var script string
	switch m.phase.Load() {
	case 0:
		script = `self.assertFalse(Path("notes/memory_summary.md").exists())`
	case 1:
		script = fmt.Sprintf(`Path("notes/memory_summary.md").write_text("v1\n%s\n")`, m.fact)
	case 2:
		script = `self.assertTrue(Path("notes/memory_summary.md").is_file())`
	case 3:
		script = `self.assertFalse(Path("notes").exists())`
	}
	file := filepath.Join(work, "test_result.py")
	body, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, append(body, []byte("        "+script+"\n")...), 0600))
}

func (m *memoryTrial) respond(t *testing.T, w http.ResponseWriter, r *http.Request) bool {
	data, err := workerRequest(r)
	if err != nil {
		t.Error(err)
		return false
	}
	body := string(data)
	phase := m.phase.Load()
	if phase > 0 && strings.Contains(body, m.automatic) {
		t.Error("automatic trial history reached another worker")
	}
	if phase != 1 && strings.Contains(body, m.private) {
		t.Error("private history reached another worker")
	}
	if phase == 3 && strings.Contains(body, m.fact) {
		t.Error("fact reached worker without mount")
	}
	// Title and other background requests must never advance the tool fixture.
	if !strings.Contains(body, "add_ad_hoc_note") {
		writeFixtureReply(w, "background")
		return true
	}
	n := m.calls.Add(1)
	if phase == 1 && n == 3 && !strings.Contains(body, "unsupported codex tool") {
		t.Error("expected PAO denial for unsupported native memory call")
	}
	if phase != 1 && n == 1 && strings.Contains(body, m.fact) != (phase == 2) {
		t.Errorf("unexpected fact visibility phase %d", phase)
	}
	if phase != 1 || n != 2 {
		return false
	}
	if !strings.Contains(body, "workspace-written") {
		t.Error("expected successful build before note")
	}
	args := map[string]string{"filename": noteFile, "note": m.fact}
	raw, _ := json.Marshal(args)
	item, _ := json.Marshal(map[string]string{"type": "function_call", "namespace": "memories", "name": "add_ad_hoc_note", "id": "fc_note", "call_id": "call_note", "arguments": string(raw)})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_note"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":%s}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_note","object":"response","status":"completed"}}

`, item)
	return true
}

func (m *memoryTrial) check(t *testing.T, i int, s *workspaceCredential) {
	t.Helper()
	want := int32(2)
	if i == 1 {
		want++
	}
	require.Equal(t, want, m.calls.Load())
	path := filepath.Join(m.root, "memory_summary.md")
	if i == 0 {
		require.NoFileExists(t, path)
	} else {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, "v1\n"+m.fact+"\n", string(data))
	}
	require.NoFileExists(t, filepath.Join(m.root, "extensions/ad_hoc/notes", noteFile))
	s.scan(t, m.root, "")
	require.NoError(t, filepath.WalkDir(m.root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		require.True(t, d.Type().IsRegular())
		require.NotContains(t, []string{"auth.json", "config.toml", "hooks.json"}, d.Name())
		require.NotEqual(t, ".jsonl", filepath.Ext(path))
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		require.False(t, strings.Contains(string(data), m.private) || strings.Contains(string(data), m.automatic), "private context in shared memory")
		return nil
	}))
}

// Exercise the configured adapter, the real CLI and the confined PAO launch
// with synthetic provider responses. A second agent gets only the tag folder.
func TestConfiguredMemory(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	root, fact := t.TempDir(), rand.Text()
	require.NoError(t, os.Mkdir(filepath.Join(root, "notes"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "memory_summary.md"), []byte("v1\n"+fact+"\n"), 0600))
	for _, name := range []string{"private", "tag", "next"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			_, _, native := npmFixture(t, home)
			require.NoError(t, exec.Command("cp", bin, native).Run())
			m := &modeTrial{mode: core.ModeAuto, assigned: true, home: home, memoryFact: fact, memoryFolder: root}
			if name == "private" {
				m.memoryFolder = ""
				m.memoryFact = rand.Text()
			}
			runConfiguredCLI(t, "shell", nil, m)
		})
	}
}
