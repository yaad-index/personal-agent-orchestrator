package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadMetricsToken(t *testing.T) {
	tok, err := readMetricsToken("", "op")
	require.NoError(t, err)
	assert.Empty(t, tok, "no file, no metrics token")

	dir := t.TempDir()
	file := func(body string) string {
		p := filepath.Join(dir, "metrics")
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	tok, err = readMetricsToken(file("scrape\n"), "op")
	require.NoError(t, err)
	assert.Equal(t, "scrape", tok)

	_, err = readMetricsToken(file(" \n"), "op")
	assert.ErrorContains(t, err, "is empty")
	_, err = readMetricsToken(file("op\n"), "op")
	assert.ErrorContains(t, err, "operator's token")
	_, err = readMetricsToken(filepath.Join(dir, "missing"), "op")
	assert.ErrorContains(t, err, "metrics.token_file")
}
