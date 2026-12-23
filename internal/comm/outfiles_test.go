package comm

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
)

// fileChan is a channel that carries files up to limit bytes of any kind, or
// photoLimit for a photo where it is set.
type fileChan struct {
	fakeChannel
	limit, photoLimit int64
}

func (c *fileChan) FileLimit(kind string) int64 {
	if kind == config.FileKindPhoto && c.photoLimit > 0 {
		return c.photoLimit
	}
	return c.limit
}

func (c *fileChan) SendFiles(context.Context, string, core.Message, []outfile.File) error { return nil }

func TestAFileLimitIsTheLowerOfTheNodesAndTheChannels(t *testing.T) {
	l, _, _ := setup(t)
	l.AddChannel(&fileChan{fakeChannel: fakeChannel{name: "tg"}, limit: 20 << 20, photoLimit: 10 << 20})
	l.AddChannel(&fakeChannel{name: "text"})
	l.SetProviders(map[string]string{"tg": "bot"})

	max, whose, ok := l.FileLimit("tg", config.FileKindDocument)
	assert.True(t, ok)
	assert.Equal(t, int64(20<<20), max, "the default and the channel's are the same")
	assert.Equal(t, "this node sends", whose, "the node's where they are equal")

	l.SetOutboundFiles(config.OutboundFiles{MaxMB: map[string]int{config.FileKindDocument: 50, config.FileKindPhoto: 4}})
	max, whose, _ = l.FileLimit("tg", config.FileKindDocument)
	assert.Equal(t, int64(20<<20), max, "never past what the channel carries")
	assert.Equal(t, "this channel carries", whose)
	max, whose, _ = l.FileLimit("tg", config.FileKindPhoto)
	assert.Equal(t, int64(4<<20), max)
	assert.Equal(t, "this node sends", whose)

	l.SetOutboundFiles(config.OutboundFiles{Providers: map[string]map[string]int{"bot": {config.FileKindVideo: 3}}})
	max, _, _ = l.FileLimit("tg", config.FileKindVideo)
	assert.Equal(t, int64(3<<20), max, "by the channel's provider")

	_, _, ok = l.FileLimit("text", config.FileKindDocument)
	assert.False(t, ok, "a channel that carries no file has no limit")
	_, _, ok = l.FileLimit("nope", config.FileKindDocument)
	assert.False(t, ok)
}

func TestACommandsFileLargerThanTheChannelSendsIsRefusedWithItsSizeAndLimit(t *testing.T) {
	l, r, _, _ := chanSetup(t)
	l.AddChannel(&fileChan{fakeChannel: fakeChannel{name: "chat"}, limit: 20 << 20})
	l.SetOutboundFiles(config.OutboundFiles{MaxMB: map[string]int{config.FileKindDocument: 1}})
	l.SetCommands(&cmdOps{file: make([]byte, 1<<20+1)})
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "/pao file a big.bin"})
	require.NoError(t, err)
	assert.Nil(t, res.File, "nothing is uploaded")
	assert.Equal(t, "big.bin: it is 1.1 MB, more than the 1 MB this node sends", res.Reply)
	assert.Empty(t, r.routed)
}

func TestACommandsFileAtTheLimitIsSent(t *testing.T) {
	l, _, _, _ := chanSetup(t)
	l.AddChannel(&fileChan{fakeChannel: fakeChannel{name: "chat"}, limit: 20 << 20})
	l.SetOutboundFiles(config.OutboundFiles{MaxMB: map[string]int{config.FileKindDocument: 1}})
	l.SetCommands(&cmdOps{file: make([]byte, 1<<20)})
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "/pao file a ok.bin"})
	require.NoError(t, err)
	require.NotNil(t, res.File)
	assert.Equal(t, "ok.bin from a", res.Reply)
}

func TestACommandsFileIsHeldToTheDocumentSizeNotItsType(t *testing.T) {
	l, _, _, _ := chanSetup(t)
	l.AddChannel(&fileChan{fakeChannel: fakeChannel{name: "chat"}, limit: 20 << 20, photoLimit: 1})
	l.SetOutboundFiles(config.OutboundFiles{Types: []string{"text/plain"}})
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	l.SetCommands(&cmdOps{file: append(png, make([]byte, 100)...)})
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "/pao file a backup.zip"})
	require.NoError(t, err)
	require.NotNil(t, res.File, "a type the agent may not send, and past a photo's limit: sent as a document all the same")
}

func TestSizesAreToldAsAPersonReadsThem(t *testing.T) {
	for _, c := range []struct {
		n    int64
		up   bool
		want string
	}{
		{512, false, "512 bytes"}, {1 << 20, false, "1 MB"}, {1 << 20, true, "1.0 MB"},
		{3 << 19, false, "1.5 MB"}, {1<<20 + 1, true, "1.1 MB"}, {20 << 20, false, "20 MB"},
	} {
		assert.Equal(t, c.want, megabytes(c.n, c.up), c.n)
	}
}
