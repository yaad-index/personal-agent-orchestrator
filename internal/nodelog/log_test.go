package nodelog

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestNodeLogSeparatesOperatorDiagnostics(t *testing.T) {
	dir := t.TempDir()
	var stderr bytes.Buffer
	l := New(dir, &stderr).With("agent", "worker", "detail", "operator only")
	l.WithGroup("request").Error("update failed", "code", 503, "error", errors.New("connection refused"), "url", "private endpoint")
	require.Contains(t, stderr.String(), "operator only")
	require.Contains(t, stderr.String(), `request.error="connection refused"`)
	b, err := os.ReadFile(filepath.Join(dir, "node.log"))
	require.NoError(t, err)
	_, event, _ := strings.Cut(string(b), " ")
	require.Equal(t, "ERROR update failed agent=\"worker\" code=503\n", event)
}

func TestNodeLogExcludesCredentialFields(t *testing.T) {
	dir := t.TempDir()
	l := New(dir, io.Discard).With("Authorization", "Bearer private-token")
	l.WithGroup("request").Error("update failed", "url", "https://user:password@host", "error", errors.New("secret-value"), "credential", "private-key")
	b, err := os.ReadFile(filepath.Join(dir, "node.log"))
	require.NoError(t, err)
	_, event, _ := strings.Cut(string(b), " ")
	require.Equal(t, "ERROR update failed\n", event)
}

func TestOversizeMessageEndsOnRuneBoundary(t *testing.T) {
	dir := t.TempDir()
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, strings.Repeat("界", segment/3), 0)
	require.NoError(t, (handler{dir: dir, stderr: io.Discard}).Handle(t.Context(), r))
	b, err := os.ReadFile(filepath.Join(dir, "node.log"))
	require.NoError(t, err)
	require.True(t, utf8.Valid(b))
	require.LessOrEqual(t, len(b), segment)
	require.Equal(t, byte('\n'), b[len(b)-1])
}

func TestRotationRestartAndFilters(t *testing.T) {
	dir := t.TempDir()
	for range 3 {
		l := New(dir, io.Discard)
		l.Info(strings.Repeat("x", segment/2))
		l.Warn("update started")
		l.Error("update failed")
	}
	for _, name := range []string{"node.log", "node.log.1"} {
		st, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err)
		require.LessOrEqual(t, st.Size(), int64(segment))
	}
	got, err := Read(dir, Filter{Level: "warn", Text: "update", Last: 3})
	require.NoError(t, err)
	require.Len(t, got.Lines, 3)
	require.Contains(t, got.Lines[0], "failed")
	at, _, _ := strings.Cut(got.Lines[1], " ")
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
