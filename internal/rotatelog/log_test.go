package rotatelog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNoticeRetentionAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notices.jsonl")
	for _, line := range []string{"[1]\n", "[2]\n", "[3]\n", "[4]\n"} {
		require.NoError(t, (Policy{MaxBytes: 4, Backups: 2}).Append(path, []byte(line)))
	}
	for suffix, want := range map[string]string{"": "[4]\n", ".1": "[3]\n", ".2": "[2]\n"} {
		data, err := os.ReadFile(path + suffix)
		require.NoError(t, err)
		require.Equal(t, want, string(data))
	}
	require.NoFileExists(t, path+".3")
	require.NoError(t, (Policy{MaxBytes: 4, Backups: 1}).Append(path, []byte("[555]\n")))
	require.NoFileExists(t, path+".2")
}
