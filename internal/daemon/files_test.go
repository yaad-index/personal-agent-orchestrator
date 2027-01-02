package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// filesFixture is an agent "a" with a workdir and an inbox inside pao's state,
// and a sibling "b" whose inbox holds a file.
type filesFixture struct {
	base, work, inbox, sibling, state string
	files                             ownFiles
}

func newFilesFixture(t *testing.T) filesFixture {
	t.Helper()
	base := t.TempDir()
	f := filesFixture{base: base, work: filepath.Join(base, "work"), state: filepath.Join(base, "state")}
	inboxes := filepath.Join(f.state, inboxDir)
	f.inbox = filepath.Join(inboxes, "a")
	for _, d := range []string{f.work, f.inbox, filepath.Join(inboxes, "b"), filepath.Join(f.work, ".git")} {
		require.NoError(t, os.MkdirAll(d, 0o700))
	}
	f.sibling = filepath.Join(inboxes, "b", "photo.jpg")
	require.NoError(t, os.WriteFile(f.sibling, []byte("not yours"), 0o600))
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a", Workdir: f.work}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "b", Workdir: filepath.Join(base, "b-work")}, registry.TempInfo{}))
	f.files = ownFiles{ownedFiles{roots: agentRoots(reg, inboxes), kept: []string{".claude"}, fences: func() []string { return []string{f.state} }}}
	return f
}

// binary is content no text tool carries through unchanged.
var binary = []byte{0x89, 'P', 'N', 'G', 0x00, 0xff, 0xfe, '\r', '\n', 0x1a, 0x00}

func TestAnAgentCopiesABinaryFileFromItsInboxIntoItsWorkdir(t *testing.T) {
	f := newFilesFixture(t)
	a := access.Agent("a")
	src := filepath.Join(f.inbox, "20261208T190000Z-0011-photo.png")
	require.NoError(t, os.WriteFile(src, binary, 0o600))

	dst := filepath.Join(f.work, "assets", "img", "photo.png")
	require.NoError(t, f.files.Copy(context.Background(), a, src, dst))
	got, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, binary, got, "byte for byte")
	info, err := os.Stat(dst)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "with its mode")
	assert.FileExists(t, src, "a copy leaves the original")

	err = f.files.Copy(context.Background(), a, src, dst)
	require.ErrorIs(t, err, errExists, "never over a file already there")
	got, _ = os.ReadFile(dst)
	assert.Equal(t, binary, got)
}

func TestAnAgentMovesFilesWithinAndBetweenItsOwnDirectories(t *testing.T) {
	f := newFilesFixture(t)
	a := access.Agent("a")
	ctx := context.Background()
	src := filepath.Join(f.inbox, "doc.pdf")
	require.NoError(t, os.WriteFile(src, binary, 0o600))

	inWork := filepath.Join(f.work, "docs", "doc.pdf")
	require.NoError(t, f.files.Move(ctx, a, src, inWork), "from its inbox into its workdir")
	assert.NoFileExists(t, src)
	got, err := os.ReadFile(inWork)
	require.NoError(t, err)
	assert.Equal(t, binary, got)

	renamed := filepath.Join(f.work, "doc-2026.pdf")
	require.NoError(t, f.files.Move(ctx, a, inWork, renamed), "within its workdir")
	assert.NoFileExists(t, inWork)
	got, err = os.ReadFile(renamed)
	require.NoError(t, err)
	assert.Equal(t, binary, got)
	info, err := os.Stat(renamed)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), linksOf(t, info), "one name left")

	other := filepath.Join(f.work, "other.txt")
	require.NoError(t, os.WriteFile(other, []byte("keep"), 0o600))
	require.ErrorIs(t, f.files.Move(ctx, a, renamed, other), errExists, "never over a file already there")
	b, _ := os.ReadFile(other)
	assert.Equal(t, "keep", string(b))
	assert.FileExists(t, renamed, "and the source stays")

	back := filepath.Join(f.inbox, "sorted", "doc.pdf")
	require.NoError(t, f.files.Move(ctx, a, renamed, back), "and back into its inbox, rearranged")
	assert.FileExists(t, back)
}

func TestAnAgentRemovesItsOwnFiles(t *testing.T) {
	f := newFilesFixture(t)
	a := access.Agent("a")
	for _, p := range []string{filepath.Join(f.inbox, "voice.ogg"), filepath.Join(f.work, "tmp.bin")} {
		require.NoError(t, os.WriteFile(p, binary, 0o600))
		require.NoError(t, f.files.Remove(context.Background(), a, p))
		assert.NoFileExists(t, p)
	}
}

func TestPaosFileToolsReachNothingButTheAgentsOwnFiles(t *testing.T) {
	f := newFilesFixture(t)
	a := access.Agent("a")
	ctx := context.Background()
	mine := filepath.Join(f.inbox, "mine.txt")
	require.NoError(t, os.WriteFile(mine, []byte("mine"), 0o600))
	outside := filepath.Join(f.base, "outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("outside"), 0o600))
	require.NoError(t, os.Symlink(f.base, filepath.Join(f.work, "out")))
	require.NoError(t, os.Symlink(f.sibling, filepath.Join(f.inbox, "sib.jpg")))
	require.NoError(t, os.Link(outside, filepath.Join(f.work, "hard.txt")))
	require.NoError(t, os.WriteFile(filepath.Join(f.state, "policy.json"), []byte("{}"), 0o600))

	for _, c := range []struct {
		why      string
		from, to string
	}{
		{"a sibling's inbox file, copied in", f.sibling, filepath.Join(f.work, "stolen.jpg")},
		{"its file, copied into a sibling's inbox", mine, filepath.Join(filepath.Dir(f.sibling), "gift.txt")},
		{"a link in its inbox to a sibling's file", filepath.Join(f.inbox, "sib.jpg"), filepath.Join(f.work, "s.jpg")},
		{"a file outside, copied in", outside, filepath.Join(f.work, "o.txt")},
		{"its file, copied out", mine, filepath.Join(f.base, "leak.txt")},
		{"copied out through a directory link", mine, filepath.Join(f.work, "out", "leak.txt")},
		{"a hard link to a file outside", filepath.Join(f.work, "hard.txt"), filepath.Join(f.work, "h.txt")},
		{"into .git", mine, filepath.Join(f.work, ".git", "hooks", "pre-commit")},
		{"into its backend's settings", mine, filepath.Join(f.work, ".claude", "settings.json")},
		{"pao's state", filepath.Join(f.state, "policy.json"), filepath.Join(f.work, "p.json")},
		{"over pao's state", mine, filepath.Join(f.state, "policy.json")},
		{"a directory", f.inbox, filepath.Join(f.work, "box")},
		{"a relative path", "mine.txt", filepath.Join(f.work, "m.txt")},
	} {
		require.ErrorIs(t, f.files.Copy(ctx, a, c.from, c.to), mcpsrv.ErrNotOwned, "copy: %s", c.why)
		require.ErrorIs(t, f.files.Move(ctx, a, c.from, c.to), mcpsrv.ErrNotOwned, "move: %s", c.why)
	}
	for _, p := range []string{f.sibling, outside, filepath.Join(f.state, "policy.json"), filepath.Join(f.work, "hard.txt"), filepath.Join(f.inbox, "sib.jpg"), f.inbox} {
		require.ErrorIs(t, f.files.Remove(ctx, a, p), mcpsrv.ErrNotOwned, "remove %s", p)
	}
	for _, p := range []string{f.sibling, outside, mine, filepath.Join(f.state, "policy.json")} {
		assert.FileExists(t, p, "untouched")
	}
	for _, p := range []string{filepath.Join(f.work, "stolen.jpg"), filepath.Join(f.base, "leak.txt"), filepath.Join(f.work, ".git", "hooks")} {
		assert.NoFileExists(t, p, "nothing made")
	}

	for _, who := range []access.Subject{access.Operator, access.Agent("nobody")} {
		require.ErrorIs(t, f.files.Copy(ctx, who, mine, filepath.Join(f.work, "x")), mcpsrv.ErrNotOwned, "%v owns none of a's files", who)
		assert.False(t, f.files.Owns(who, mine))
	}
	assert.True(t, f.files.Owns(a, mine))
}

func linksOf(t *testing.T, info os.FileInfo) uint64 {
	t.Helper()
	return workfile.Links(info)
}

// TestAnAgentKeepsAnAttachmentInItsWorkdirUnaskedOnARealNode is the whole of
// it on a running node: the agent copies a binary file pao kept in its inbox
// into its workdir over pao's MCP surface, unasked, and works on its inbox
// through its own tools; a sibling's inbox, planted beside it, is refused
// without a question, and a write into it is put to the operator.
func TestAnAgentKeepsAnAttachmentInItsWorkdirUnaskedOnARealNode(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "hi", "name", "a")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: hi", n.next(t).Text)

	inbox := filepath.Join(n.stateDir, inboxDir, "a")
	require.NoError(t, os.MkdirAll(inbox, 0o700))
	src := filepath.Join(inbox, "20261208T190000Z-0011-photo.png")
	require.NoError(t, os.WriteFile(src, binary, 0o600))
	sibling := filepath.Join(n.stateDir, inboxDir, "b", "photo.png")
	require.NoError(t, os.MkdirAll(filepath.Dir(sibling), 0o700))
	require.NoError(t, os.WriteFile(sibling, []byte("not yours"), 0o600))

	cs := mcpSession(t, n, agentToken(t, n, "a"))
	dst := filepath.Join(n.dir, "assets", "photo.png")
	out := mcpCall[struct {
		Path string `json:"path"`
	}](t, cs, mcpsrv.ToolCopyFile, map[string]any{"from": src, "to": dst})
	assert.Equal(t, dst, out.Path)
	got, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, binary, got, "copied byte for byte, and no question was put: the gate would have waited")
	mcpCall[struct{}](t, cs, mcpsrv.ToolRemoveFile, map[string]any{"path": src})
	assert.NoFileExists(t, src, "its inbox is its own to clear")

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: mcpsrv.ToolCopyFile, Arguments: map[string]any{"from": sibling, "to": filepath.Join(n.dir, "stolen.png")}})
	require.NoError(t, err)
	assert.True(t, res.IsError, "a sibling's inbox is refused")
	assert.NoFileExists(t, filepath.Join(n.dir, "stolen.png"))
	qs, err := n.client.Questions(ctx)
	require.NoError(t, err)
	assert.Empty(t, qs, "refused, never asked")

	d := decisionWithin(t, askGate(t, n, "Write", `{"file_path":"`+filepath.Join(inbox, "notes.txt")+`","content":"x"}`))
	assert.Equal(t, "workdir", d.Via, "a write into its own inbox")
	ch := askGate(t, n, "Write", `{"file_path":"`+filepath.Join(filepath.Dir(sibling), "gift.txt")+`","content":"x"}`)
	require.NoError(t, n.client.Decide(ctx, nextQuestion(t, n), "deny", "no"))
	d = decisionWithin(t, ch)
	assert.Equal(t, "operator", d.Via, "a write into a sibling's inbox is put to the operator")
}

// TestACopyRefusesAFileGivenASecondNameAfterItWasPlaced is the check made when
// pao acts: a hard link made between the gate's decision and the copy is still
// not copied.
func TestACopyRefusesAFileGivenASecondNameAfterItWasPlaced(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o600))
	require.NoError(t, os.Link(filepath.Join(dir, "a.txt"), filepath.Join(t.TempDir(), "elsewhere.txt")))
	r, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() { _ = r.Close() }()
	err = copyIn(rooted{dir, "a.txt", r}, rooted{dir, "b.txt", r})
	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(dir, "b.txt"))
}

// TestAHandedFileIsUsableByATemporaryAgentUnasked follows a file a person hands
// a temporary agent, whose workdir is inside pao's state as a launched one's
// is: kept in its inbox, it is the agent's own to read, and pao's copy brings
// it into the workdir byte for byte, with nothing asked (issue #388).
func TestAHandedFileIsUsableByATemporaryAgentUnasked(t *testing.T) {
	state := t.TempDir()
	work := filepath.Join(state, "temp", "tmp-x")
	require.NoError(t, os.MkdirAll(work, 0o700))
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-x", Workdir: work}, registry.TempInfo{Created: time.Now()}))
	pdf := "%PDF-1.7\n\x00\xff\xfe\r\n\x1a binary"
	b := newInbox(state, map[string]adapter.Adapter{"tg": &fetchAdapter{files: map[string]string{"f1": pdf}}}, reg, config.DefaultInboxMaxMB<<20)
	in := mediaIn("file", "report.pdf")
	in.Agent = "tmp-x"
	got, err := b.Take(context.Background(), in)
	require.NoError(t, err)
	kept := got.Attachment.Ref

	owned := ownedFiles{roots: agentRoots(reg, filepath.Join(state, inboxDir)), kept: []string{".claude"}, fences: func() []string { return []string{state} }}
	assert.True(t, owned.Owns("tmp-x", kept), "the kept file is its own, read unasked")
	dst := filepath.Join(work, "incoming", "report.pdf")
	assert.True(t, owned.Owns("tmp-x", dst), "and so is where it goes in its workdir")

	require.NoError(t, ownFiles{owned}.Copy(context.Background(), access.Agent("tmp-x"), kept, dst))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, pdf, string(data), "byte for byte")
}

func TestConfinedUploadToTagMount(t *testing.T) {
	confine, ok := confining(t)
	if !ok {
		t.Skip("this node cannot confine")
	}
	folder := t.TempDir()
	ro := t.TempDir()
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.UIUploadMaxMB = 1
		link := filepath.Join(filepath.Dir(cfg.Orchestrator.StateDir), "s")
		require.NoError(t, os.Symlink(cfg.Orchestrator.StateDir, link))
		cfg.Orchestrator.StateDir = link
		cfg.Orchestrator.Tags = map[string]config.Bundle{"data": {Mounts: []config.TagMount{{Folder: folder, At: "data", Mode: config.MountReadWrite}, {Folder: ro, At: "docs", Mode: config.MountReadOnly}}}}
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "data")
		cfg.Profiles[0].Mode = core.ModeAuto
	}, confine)
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "a", "start"))
	src := uploadImage(t, n)
	cs := mcpSession(t, n, agentToken(t, n, "a"))
	at := filepath.Join(n.dir, "data")
	mcpCall[struct{}](t, cs, mcpsrv.ToolCopyFile, map[string]any{"from": src, "to": filepath.Join(at, "images", "photo.png")})
	got, err := os.ReadFile(filepath.Join(folder, "images", "photo.png"))
	assert.NoError(t, err)
	assert.Equal(t, binary, got)
	moved := filepath.Join(at, "moved.png")
	mcpCall[struct{}](t, cs, mcpsrv.ToolMoveFile, map[string]any{"from": filepath.Join(at, "images", "photo.png"), "to": moved})
	require.NoFileExists(t, filepath.Join(folder, "images", "photo.png"))
	got, err = os.ReadFile(filepath.Join(folder, "moved.png"))
	require.NoError(t, err)
	assert.Equal(t, binary, got)
	mcpCall[struct{}](t, cs, mcpsrv.ToolRemoveFile, map[string]any{"path": moved})
	require.NoFileExists(t, filepath.Join(folder, "moved.png"))
	refuse := func(sub string) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: mcpsrv.ToolCopyFile, Arguments: map[string]any{"from": src, "to": filepath.Join(n.dir, sub, "blocked.png")}})
		require.NoError(t, err)
		require.True(t, res.IsError)
	}
	refuse("docs")
	assert.NoFileExists(t, filepath.Join(ro, "blocked.png"))
	assert.NoFileExists(t, filepath.Join(n.dir, "docs", "blocked.png"))
	require.NoError(t, os.Symlink("..", filepath.Join(folder, "alias")))
	refuse("data/alias")
	assert.NoFileExists(t, filepath.Join(n.dir, "blocked.png"))
	mcpCall[struct{}](t, cs, mcpsrv.ToolMoveFile, map[string]any{"from": src, "to": moved})
	require.NoFileExists(t, src)
	got, err = os.ReadFile(filepath.Join(folder, "moved.png"))
	require.NoError(t, err)
	assert.Equal(t, binary, got)
	src = uploadImage(t, n)
	require.NoError(t, os.Remove(filepath.Join(n.stateDir, "egress", "a", "ns.pid")))
	refuse("data/missing")
	entries, err := os.ReadDir(at)
	require.NoError(t, err)
	assert.Empty(t, entries)
	require.NoError(t, n.client.AgentAction(ctx, "a", "restart"))
}

func uploadImage(t *testing.T, n *node) string {
	t.Helper()
	sum := sha256.Sum256(binary)
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	send := func(method, path string, data []byte, headers map[string]string, status int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, n.url+path, bytes.NewReader(data))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+n.token)
		req.Header.Set("Tus-Resumable", "1.0.0")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = res.Body.Close()
		require.Equal(t, status, res.StatusCode)
		return res.Header.Get("Location")
	}
	location := send("POST", "/v1/uploads/", nil, map[string]string{
		"Upload-Length":   fmt.Sprint(len(binary)),
		"Upload-Metadata": "agent " + enc("a") + ",filename " + enc("photo.png") + ",filetype " + enc("image/png") + ",sha256 " + enc(fmt.Sprintf("%x", sum)),
	}, 201)
	send("PATCH", location, binary, map[string]string{
		"Content-Type": "application/offset+octet-stream", "Upload-Offset": "0", "Upload-Checksum": "sha256 " + base64.StdEncoding.EncodeToString(sum[:]),
	}, 204)
	inbox := filepath.Join(n.stateDir, inboxDir, "a")
	entries, err := os.ReadDir(inbox)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	return filepath.Join(inbox, entries[0].Name())
}
