package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
)

// layerFake takes up to perCall files and records each send.
type layerFake struct {
	perCall int
	agent   string
	text    string
	got     []outfile.File
	err     error
}

func (l *layerFake) FilesPerCall() int { return l.perCall }
func (l *layerFake) SendFiles(_ context.Context, agent, text string, files []outfile.File) (string, error) {
	l.agent, l.text, l.got = agent, text, files
	return "private:alice@chat", l.err
}

func senderFor(f filesFixture, l *layerFake) fileSender {
	return fileSender{owned: f.files.owned, layer: l}
}

// pngBytes is the start of a PNG image, as its content says.
var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func TestAnAgentsOwnFilesAreReadAndSentAsWhatTheyAre(t *testing.T) {
	f := newFilesFixture(t)
	png := filepath.Join(f.work, "out", "chart.png")
	require.NoError(t, os.MkdirAll(filepath.Dir(png), 0o700))
	require.NoError(t, os.WriteFile(png, pngBytes, 0o600))
	note := filepath.Join(f.inbox, "20261223T060000Z-1-note.md")
	require.NoError(t, os.WriteFile(note, []byte("# hi\n"), 0o600))
	l := &layerFake{perCall: 5}

	out, err := senderFor(f, l).SendFiles(context.Background(), access.Agent("a"), []string{png, note}, "the chart")
	require.NoError(t, err)
	assert.Equal(t, mcpsrv.FilesSent{To: "private:alice@chat", Files: []mcpsrv.SentFile{
		{Name: "chart.png", Type: "image/png", Size: int64(len(pngBytes))},
		{Name: "20261223T060000Z-1-note.md", Type: "text/markdown", Size: 5},
	}}, out)
	assert.Equal(t, "a", l.agent)
	assert.Equal(t, "the chart", l.text)
	require.Len(t, l.got, 2)
	assert.Equal(t, outfile.New("chart.png", pngBytes), l.got[0], "by its name alone, its content read")
}

func TestAFileThatIsMissingOrNotTheAgentsIsRefusedAlike(t *testing.T) {
	f := newFilesFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.work, ".git", "config"), []byte("x"), 0o600))
	outside := filepath.Join(f.base, "outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o600))
	link := filepath.Join(f.work, "link.txt")
	require.NoError(t, os.Symlink(outside, link))
	statefile := filepath.Join(f.state, "secrets.txt")
	require.NoError(t, os.WriteFile(statefile, []byte("x"), 0o600))
	l := &layerFake{perCall: 5}
	for name, p := range map[string]string{
		"missing":          filepath.Join(f.work, "nope.png"),
		"a sibling's":      f.sibling,
		"in .git":          filepath.Join(f.work, ".git", "config"),
		"outside":          outside,
		"a link out":       link,
		"pao's state":      statefile,
		"relative":         "chart.png",
		"another's inbox":  filepath.Join(f.state, inboxDir, "b", "photo.jpg"),
		"the inbox itself": f.inbox,
	} {
		_, err := senderFor(f, l).SendFiles(context.Background(), access.Agent("a"), []string{p}, "")
		require.Error(t, err, name)
		assert.ErrorIs(t, err, mcpsrv.ErrNotOwned, name)
		assert.ErrorIs(t, senderFor(f, l).Present(access.Agent("a"), []string{p}), mcpsrv.ErrNotOwned, "refused before the gate too: %s", name)
	}
	mine := filepath.Join(f.work, "mine.txt")
	require.NoError(t, os.WriteFile(mine, []byte("x"), 0o600))
	for _, who := range []access.Subject{access.Operator, {Kind: access.KindOperator, Name: "a"}} {
		_, err := senderFor(f, l).SendFiles(context.Background(), who, []string{mine}, "")
		assert.ErrorIs(t, err, mcpsrv.ErrNotOwned, "only an agent has files of its own, whatever the name")
		assert.ErrorIs(t, senderFor(f, l).Present(who, []string{mine}), mcpsrv.ErrNotOwned)
	}
	assert.NoError(t, senderFor(f, l).Present(access.Agent("a"), []string{mine}))
	dir := filepath.Join(f.work, "adir")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	assert.ErrorIs(t, senderFor(f, l).Present(access.Agent("a"), []string{mine, dir}), mcpsrv.ErrNotOwned, "every path, not the first alone")
	assert.Nil(t, l.got, "nothing sent")
}

func TestOnlyARegularFileOfItsOwnIsSent(t *testing.T) {
	f := newFilesFixture(t)
	dir := filepath.Join(f.work, "dir")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	mine := filepath.Join(f.work, "mine.txt")
	require.NoError(t, os.WriteFile(mine, []byte("x"), 0o600))
	hard := filepath.Join(f.work, "hard.txt")
	require.NoError(t, os.Link(mine, hard))
	l := &layerFake{perCall: 5}
	for name, p := range map[string]string{"a directory": dir, "a hard link": hard} {
		_, err := senderFor(f, l).SendFiles(context.Background(), access.Agent("a"), []string{p}, "")
		assert.ErrorIs(t, err, mcpsrv.ErrNotOwned, name)
	}
	assert.Nil(t, l.got)
}

func TestALinkWithinTheWorkdirIsSentAsTheFileItNames(t *testing.T) {
	f := newFilesFixture(t)
	real := filepath.Join(f.work, "real.md")
	require.NoError(t, os.WriteFile(real, []byte("# r\n"), 0o600))
	link := filepath.Join(f.work, "latest.md")
	require.NoError(t, os.Symlink(real, link))
	l := &layerFake{perCall: 5}
	out, err := senderFor(f, l).SendFiles(context.Background(), access.Agent("a"), []string{link}, "")
	require.NoError(t, err)
	assert.Equal(t, "latest.md", out.Files[0].Name, "named as the agent named it")
	assert.Equal(t, []byte("# r\n"), l.got[0].Data)
}

func TestTooManyFilesAreRefusedBeforeAnyIsRead(t *testing.T) {
	f := newFilesFixture(t)
	l := &layerFake{perCall: 1}
	_, err := senderFor(f, l).SendFiles(context.Background(), access.Agent("a"), []string{filepath.Join(f.work, "nope1"), filepath.Join(f.work, "nope2")}, "")
	assert.EqualError(t, err, "2 files, more than the 1 one send takes", "not that either is missing")
}

func TestAFileLargerThanAnyChannelCarriesIsNotRead(t *testing.T) {
	f := newFilesFixture(t)
	big := filepath.Join(f.work, "big.bin")
	require.NoError(t, os.WriteFile(big, nil, 0o600))
	require.NoError(t, os.Truncate(big, maxSent+1))
	atLimit := filepath.Join(f.work, "ok.bin")
	require.NoError(t, os.WriteFile(atLimit, nil, 0o600))
	require.NoError(t, os.Truncate(atLimit, maxSent))
	l := &layerFake{perCall: 5}
	_, err := senderFor(f, l).SendFiles(context.Background(), access.Agent("a"), []string{big}, "")
	assert.ErrorContains(t, err, "larger than 50 MB, more than any channel carries")
	assert.Nil(t, l.got)
	_, err = senderFor(f, l).SendFiles(context.Background(), access.Agent("a"), []string{atLimit}, "")
	require.NoError(t, err)
	assert.Len(t, l.got[0].Data, maxSent)
}

func TestTheLayersRefusalIsTheSendersAnswer(t *testing.T) {
	f := newFilesFixture(t)
	mine := filepath.Join(f.work, "mine.txt")
	require.NoError(t, os.WriteFile(mine, []byte("x"), 0o600))
	l := &layerFake{perCall: 5, err: errors.New("agent \"a\" has no user to send a file to")}
	_, err := senderFor(f, l).SendFiles(context.Background(), access.Agent("a"), []string{mine}, "")
	assert.EqualError(t, err, "agent \"a\" has no user to send a file to")
}

// TestAReadRefusesWhatIsNoLongerAFileOfItsOwnWhenItIsOpened is the check made
// as pao reads: a file given a second name, or turned into a directory, after
// it was placed is still not sent.
func TestAReadRefusesWhatIsNoLongerAFileOfItsOwnWhenItIsOpened(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o600))
	data, err := readIn(dir, "a.txt", "/w/a.txt")
	require.NoError(t, err)
	assert.Equal(t, []byte("x"), data)

	require.NoError(t, os.Link(filepath.Join(dir, "a.txt"), filepath.Join(t.TempDir(), "elsewhere.txt")))
	_, err = readIn(dir, "a.txt", "/w/a.txt")
	assert.EqualError(t, err, "/w/a.txt: not a file of its own")

	require.NoError(t, os.Mkdir(filepath.Join(dir, "d"), 0o700))
	_, err = readIn(dir, "d", "/w/d")
	assert.EqualError(t, err, "/w/d: not a file of its own")

	_, err = readIn(dir, "gone.txt", "/w/gone.txt")
	assert.ErrorIs(t, err, mcpsrv.ErrNotOwned, "gone by then: refused as any missing file is")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b"), 0o600))
	require.NoError(t, os.Symlink("b.txt", filepath.Join(dir, "l.txt")))
	data, err = readIn(dir, "l.txt", "/w/l.txt")
	require.NoError(t, err, "a link in its place by then that stays in the directory: the file it names, still its own")
	assert.Equal(t, []byte("b"), data)

	outside := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outside, []byte("s"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out.txt")))
	_, err = readIn(dir, "out.txt", "/w/out.txt")
	assert.ErrorIs(t, err, mcpsrv.ErrNotOwned, "a link in its place by then that leads out is never followed there")
	require.NoError(t, os.Symlink("../"+filepath.Base(filepath.Dir(outside))+"/secret.txt", filepath.Join(dir, "up.txt")))
	_, err = readIn(dir, "up.txt", "/w/up.txt")
	assert.ErrorIs(t, err, mcpsrv.ErrNotOwned, "nor one that climbs out")
}

// TestAReadRefusesANamedPipeWithoutWaitingOnIt: a pipe in the workdir, with
// no writer, is refused at once rather than holding the call open.
func TestAReadRefusesANamedPipeWithoutWaitingOnIt(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600))
	done := make(chan error, 1)
	go func() {
		_, err := readIn(dir, "pipe", "/w/pipe")
		done <- err
	}()
	select {
	case err := <-done:
		assert.EqualError(t, err, "/w/pipe: not a file of its own")
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited on the pipe")
	}
}

// TestSendFileOnARealNodeReachesTheLayerAndSaysWhyNothingWent is send_file on
// a running node: offered to the agent, its own file read, and refused by the
// layer with the reason, since the node's one channel, the local one, carries
// no file. The agent asks first, as in ask mode it does for any tool.
func TestSendFileOnARealNodeReachesTheLayerAndSaysWhyNothingWent(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "hi", "name", "a")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: hi", n.next(t).Text)
	mine := filepath.Join(n.dir, "chart.png")
	require.NoError(t, os.WriteFile(mine, pngBytes, 0o600))
	cs := mcpSession(t, n, agentToken(t, n, "a"))
	tools, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	assert.Contains(t, names, mcpsrv.ToolSendFile)

	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: mcpsrv.ToolSendFile, Arguments: map[string]any{"paths": []string{mine}, "text": "the chart"}})
		assert.NoError(t, err)
		done <- res
	}()
	// The agent asks by default, and a send is no exception (ADR-0118 point 9).
	require.NoError(t, n.client.Decide(ctx, nextQuestion(t, n), "allow", ""))
	var res *mcp.CallToolResult
	select {
	case res = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("send_file did not answer once allowed")
	}
	require.True(t, res.IsError)
	assert.Contains(t, res.Content[0].(*mcp.TextContent).Text, "has no conversation pao can send a file to")
}
