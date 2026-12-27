package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// startCheckTimeout bounds one start check.
const startCheckTimeout = 2 * time.Minute

// StartCheck is the Lifecycle of a node that starts itself again by exec once
// the install returns, so it cannot watch the new build serve. A build is
// started only far enough to be checked: it must run on this machine and
// accept the node's configuration (`pao config check`), or the install puts
// the previous build back. It migrates nothing: a release needing a
// configuration migration names it, and it is run by hand.
type StartCheck struct {
	// Config is the path of the node's configuration.
	Config string
	// Env is the environment the check runs with: the one the node started
	// with, so the configuration reads as it will.
	Env []string
}

// Migrate changes nothing.
func (StartCheck) Migrate(context.Context, string) (func() error, error) { return nil, nil }

// Restart checks that binary accepts the configuration.
func (c StartCheck) Restart(ctx context.Context, binary string) error {
	if c.Config == "" {
		return errors.New("no configuration to check the build against")
	}
	ctx, cancel := context.WithTimeout(ctx, startCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "config", "check", c.Config)
	cmd.Env = c.Env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		said := strings.TrimSpace(out.String())
		if len(said) > 500 {
			said = "..." + said[len(said)-500:]
		}
		if said == "" {
			return fmt.Errorf("the build failed its start check: %w", err)
		}
		return fmt.Errorf("the build failed its start check: %w: %s", err, said)
	}
	return nil
}
