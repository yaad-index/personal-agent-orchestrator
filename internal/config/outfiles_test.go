package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const chatProvider = "providers:\n  - name: chat\n    kind: bot\n    credential_env: CHAT_TOKEN\n"

func TestOutboundFilesDefault(t *testing.T) {
	cfg, err := loadNode(t, "")
	require.NoError(t, err)
	f := cfg.Orchestrator.OutboundFiles
	assert.Equal(t, 5, f.MaxPerCall)
	for kind, mb := range map[string]int{FileKindPhoto: 10, FileKindVoice: 20, FileKindVideo: 20, FileKindDocument: 20} {
		assert.Equal(t, mb, f.MB("chat", kind), kind)
	}
	for _, t2 := range []string{"image/png", "audio/ogg", "video/mp4", "text/plain", "text/markdown", "text/csv", "application/pdf"} {
		assert.True(t, f.Allows(t2), t2)
	}
	for _, t2 := range []string{"application/zip", "application/octet-stream", "text/html", "application/x-sh", "", "image"} {
		assert.False(t, f.Allows(t2), t2)
	}
}

func TestOutboundFilesAreSetKindByKindAndProviderByProvider(t *testing.T) {
	cfg, err := loadNode(t, chatProvider+"outbound_files:\n  max_per_call: 2\n  types: [application/zip, image/*]\n  max_mb: {document: 50}\n  providers:\n    chat: {document: 7, photo: 3}\n")
	require.NoError(t, err)
	f := cfg.Orchestrator.OutboundFiles
	assert.Equal(t, 2, f.MaxPerCall)
	assert.Equal(t, 7, f.MB("chat", FileKindDocument), "the provider's own size first")
	assert.Equal(t, 3, f.MB("chat", FileKindPhoto))
	assert.Equal(t, 20, f.MB("chat", FileKindVideo), "a kind the provider leaves out has the node's")
	assert.Equal(t, 50, f.MB("other", FileKindDocument), "another provider has the node's")
	assert.Equal(t, 10, f.MB("other", FileKindPhoto), "a kind the node leaves out has the default")
	assert.True(t, f.Allows("application/zip"))
	assert.True(t, f.Allows("image/gif"), "a family names every type in it")
	assert.True(t, f.Allows("image/png; charset=binary"), "parameters do not count")
	assert.False(t, f.Allows("application/pdf"), "types set replace the defaults")
	assert.False(t, f.Allows("video/mp4"))
}

func TestOutboundFilesAreRefused(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"negative count":   {"outbound_files: {max_per_call: -1}\n", "max_per_call must be positive"},
		"not a type":       {"outbound_files: {types: [pdf]}\n", `"pdf" is not a media type`},
		"upper case":       {"outbound_files: {types: [Image/PNG]}\n", "is not a media type"},
		"a parameter":      {"outbound_files: {types: [\"text/plain; charset=utf-8\"]}\n", "is not a media type"},
		"any type":         {"outbound_files: {types: [\"*/*\"]}\n", "is not a media type"},
		"no such kind":     {"outbound_files: {max_mb: {audio: 5}}\n", `no kind of file "audio"`},
		"zero":             {"outbound_files: {max_mb: {photo: 0}}\n", "outbound_files.max_mb.photo must be 1 to 2000"},
		"too large":        {"outbound_files: {max_mb: {video: 2001}}\n", "outbound_files.max_mb.video must be 1 to 2000"},
		"no such provider": {"outbound_files: {providers: {tg: {photo: 5}}}\n", `no provider named "tg"`},
		"provider kind":    {chatProvider + "outbound_files: {providers: {chat: {photo: 2001}}}\n", "outbound_files.providers.chat.photo must be 1 to 2000"},
		"unknown key":      {"outbound_files: {max_files: 3}\n", "max_files"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadNode(t, c.body)
			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestOutboundFileSizesAtTheirBounds(t *testing.T) {
	cfg, err := loadNode(t, "outbound_files: {max_mb: {photo: 1, document: 2000}}\n")
	require.NoError(t, err)
	assert.Equal(t, 1, cfg.Orchestrator.OutboundFiles.MB("x", FileKindPhoto))
	assert.Equal(t, 2000, cfg.Orchestrator.OutboundFiles.MB("x", FileKindDocument))
}
