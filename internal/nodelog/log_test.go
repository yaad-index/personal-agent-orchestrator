package nodelog

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBothDestinationsExcludeCredentials(t *testing.T) {
	dir := t.TempDir()
	var stderr bytes.Buffer
	l := New(dir, &stderr).With("Authorization", "Bearer private-token")
	l.WithGroup("request").Error("update failed", "url", "https://user:password@host", "error", errors.New("secret-value"), "credential", "private-key")
	b, err := os.ReadFile(filepath.Join(dir, "node.log"))
	require.NoError(t, err)
	require.Equal(t, stderr.String(), string(b))
	_, event, _ := strings.Cut(string(b), " ")
	require.Equal(t, "ERROR update failed\n", event)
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
	one, err := Read(dir, Filter{Since: at, Until: at})
	require.NoError(t, err)
	require.Equal(t, got.Lines[1:2], one.Lines)
	for _, q := range []Filter{{Last: -1}, {Last: 1001}, {Level: "bad"}, {Since: "bad"}} {
		_, err = Read(dir, q)
		require.Error(t, err)
	}
}
