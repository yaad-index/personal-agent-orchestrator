package daemon

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// readMetricsToken reads the metrics token from path, the file
// metrics.token_file names (ADR-0156 point 2). An empty path is no token. A
// file that cannot be read, is empty, or holds the operator's token is an
// error: the scraper would either be locked out or hold every right on the
// listener.
func readMetricsToken(path, operator string) (string, error) {
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("metrics.token_file: %w", err)
	}
	tok := strings.TrimSpace(string(b))
	switch {
	case tok == "":
		return "", fmt.Errorf("metrics.token_file: %s is empty", path)
	case tok == operator:
		return "", errors.New("metrics.token_file holds the operator's token; give the scraper a token of its own")
	}
	return tok, nil
}
