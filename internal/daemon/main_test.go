package daemon

import (
	"fmt"
	"os"
	"testing"
)

// TestMain gives the package's tests a home of their own, so what their
// agents' backends keep in a home stays out of the user's running them.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "pao-daemon-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Setenv("HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
