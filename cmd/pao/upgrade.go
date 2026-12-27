package main

import (
	"fmt"
	"io"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// ConfigUpgradeCmd applies this build's upgrades to a node's configuration
// file. An update runs it with the build it installs, before starting it, and
// puts the file back if the build then fails to serve (ADR-0137 point 4).
type ConfigUpgradeCmd struct {
	Path string `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
}

// Run implements config upgrade.
func (c ConfigUpgradeCmd) Run() error { return c.run(os.Stdout) }

func (c ConfigUpgradeCmd) run(w io.Writer) error {
	applied, err := config.UpgradeFile(c.Path)
	if err != nil {
		return err
	}
	for _, name := range applied {
		if _, err := fmt.Fprintln(w, "upgraded: "+name); err != nil {
			return err
		}
	}
	return nil
}
