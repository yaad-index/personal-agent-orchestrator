package nodelog

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/rotate"
)

func TestNodeLogMirrorsOperatorDiagnostics(t *testing.T) {
	dir := t.TempDir()
	var stderr bytes.Buffer
	l := New(dir, &stderr).With("agent", "worker", "detail", "install")
	l.WithGroup("request").Error("update failed", "code", 503, "error", errors.New("connection refused"), "host", "example.invalid", "port", 443, "ip", "192.0.2.1")
	require.Contains(t, stderr.String(), "install")
	require.Contains(t, stderr.String(), `request.error="connection refused"`)
	b, err := os.ReadFile(filepath.Join(dir, "node.log"))
	require.NoError(t, err)
	require.Equal(t, stderr.String(), string(b))
	require.Contains(t, string(b), "request.host=example.invalid request.port=443 request.ip=192.0.2.1")
}

func TestOversizeMessageEndsOnRuneBoundary(t *testing.T) {
	dir := t.TempDir()
	New(dir, io.Discard).Info(strings.Repeat("界", maxRecord/3))
	b, err := os.ReadFile(filepath.Join(dir, "node.log"))
	require.NoError(t, err)
	require.True(t, utf8.Valid(b))
	require.LessOrEqual(t, len(b), maxRecord)
	require.Equal(t, byte('\n'), b[len(b)-1])
}

func TestRotationRestartAndFilters(t *testing.T) {
	dir := t.TempDir()
	for range 3 {
		l := newLogger(dir, io.Discard, rotate.File{MaxSize: maxRecord})
		l.Info(strings.Repeat("x", maxRecord/2))
		l.Warn("update started")
		l.Error("update failed")
	}
	for _, name := range []string{"node.log", "node.log.1"} {
		st, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err)
		require.LessOrEqual(t, st.Size(), int64(maxRecord))
	}
	got, err := Read(dir, Filter{Level: "warn", Text: "update", Last: 3})
	require.NoError(t, err)
	require.Len(t, got.Lines, 3)
	require.Contains(t, got.Lines[0], "failed")
	at, _, _ := strings.Cut(got.Lines[1], " ")
	at = strings.TrimPrefix(at, "time=")
	for _, text := range []string{at, "WARN"} {
		matches, err := Read(dir, Filter{Text: text})
		require.NoError(t, err)
		require.Empty(t, matches.Lines)
	}
	one, err := Read(dir, Filter{Since: at, Until: at})
	require.NoError(t, err)
	require.Equal(t, got.Lines[1:2], one.Lines)
	for _, q := range []Filter{{Last: -1}, {Last: 1001}, {Level: "bad"}, {Since: "bad"}} {
		_, err = Read(dir, q)
		require.Error(t, err)
	}
}

func TestConfiguredHistoryAcrossHandoff(t *testing.T) {
	dir := t.TempDir()
	policy := rotate.File{MaxSize: 100, Keep: 2}
	parent := newLogger(dir, io.Discard, policy)
	parent.Info("discarded")
	child := newLogger(dir, io.Discard, policy)
	child.Info("started")
	parent.Warn("handoff")
	child.Error("failed")
	got, err := Read(dir, Filter{})
	require.NoError(t, err)
	require.Len(t, got.Lines, 3)
	for i, msg := range []string{"started", "handoff", "failed"} {
		require.Contains(t, got.Lines[i], msg)
	}
}
