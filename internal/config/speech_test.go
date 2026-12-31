package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestASpeechEndpointIsReadWithItsDefaults(t *testing.T) {
	cfg, err := loadNode(t, "speech:\n  url: http://stt.lan:8123/v1/\n")
	require.NoError(t, err)
	require.NotNil(t, cfg.Orchestrator.Speech)
	assert.Equal(t, Speech{URL: "http://stt.lan:8123/v1", MaxSeconds: DefaultSpeechSeconds}, *cfg.Orchestrator.Speech, "the trailing slash trimmed, ten minutes by default")

	cfg, err = loadNode(t, "secrets:\n  - {name: stt, file: /dev/null}\nspeech:\n  url: https://stt.example/v1\n  language: de\n  secret: stt\n  max_seconds: 120\n")
	require.NoError(t, err)
	assert.Equal(t, Speech{URL: "https://stt.example/v1", Language: "de", Secret: "stt", MaxSeconds: 120}, *cfg.Orchestrator.Speech)

	cfg, err = loadNode(t, "")
	require.NoError(t, err)
	assert.Nil(t, cfg.Orchestrator.Speech, "none by default: audio goes nowhere")
}

func TestASpeechEndpointIsRefused(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"no url":         {"speech: {language: en}\n", "speech.url"},
		"not http":       {"speech: {url: ftp://x/v1}\n", "speech.url"},
		"a credential":   {"speech: {url: \"https://u:p@x/v1\"}\n", "no credential or query"},
		"a query":        {"speech: {url: \"https://x/v1?key=1\"}\n", "no credential or query"},
		"bad language":   {"speech: {url: https://x/v1, language: English}\n", "ISO 639-1"},
		"no such secret": {"speech: {url: https://x/v1, secret: nope}\n", `no secret named "nope"`},
		"injected":       {"secrets:\n  - {name: s, env: PAO_S, inject: {hosts: [api.example.com], env: X}}\nspeech: {url: https://x/v1, secret: s}\n", "injected"},
		"negative":       {"speech: {url: https://x/v1, max_seconds: -1}\n", "max_seconds"},
		"unknown key":    {"speech: {url: https://x/v1, model: whisper}\n", "model"},
	} {
		_, err := loadNode(t, c.body)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestInboxDaysDefaultsAndMustBePositive(t *testing.T) {
	cfg, err := loadNode(t, "")
	require.NoError(t, err)
	assert.Equal(t, DefaultInboxDays, cfg.Orchestrator.InboxDays)
	cfg, err = loadNode(t, "inbox_days: 7\n")
	require.NoError(t, err)
	assert.Equal(t, 7, cfg.Orchestrator.InboxDays)
	_, err = loadNode(t, "inbox_days: -1\n")
	assert.ErrorContains(t, err, "inbox_days must be positive")
}

func TestInboxMaxMBDefaultsAndIsBounded(t *testing.T) {
	cfg, err := loadNode(t, "")
	require.NoError(t, err)
	assert.Equal(t, 20, cfg.Orchestrator.InboxMaxMB, "the cap as it was")
	cfg, err = loadNode(t, "inbox_max_mb: 100\n")
	require.NoError(t, err)
	assert.Equal(t, 100, cfg.Orchestrator.InboxMaxMB)
	cfg, err = loadNode(t, "inbox_max_mb: 2000\n")
	require.NoError(t, err)
	assert.Equal(t, 2000, cfg.Orchestrator.InboxMaxMB)
	for _, bad := range []string{"-1", "2001"} {
		_, err = loadNode(t, "inbox_max_mb: "+bad+"\n")
		assert.ErrorContains(t, err, "inbox_max_mb must be 1 to 2000", bad)
	}
}

func TestUIUploadLimit(t *testing.T) {
	cfg, err := loadNode(t, "")
	require.NoError(t, err)
	require.Equal(t, 4096, cfg.Orchestrator.UIUploadMaxMB)
	cfg, err = loadNode(t, "ui_upload_max_mb: 8192\n")
	require.NoError(t, err)
	require.Equal(t, 8192, cfg.Orchestrator.UIUploadMaxMB)
	_, err = loadNode(t, "ui_upload_max_mb: -1\n")
	require.ErrorContains(t, err, "ui_upload_max_mb")
}
