package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// An Upgrade is a change a build makes to the configuration file of a node an
// earlier build ran, before the build first starts on it. An update runs the
// upgrades of the build it installs (`pao config upgrade`) and, when the build
// then fails to serve, puts the file back as it was (ADR-0137 point 4).
type Upgrade struct {
	// Name says what the upgrade changes.
	Name string
	// Apply returns the file changed, and false when it needs no change.
	Apply func(raw []byte) (out []byte, changed bool, err error)
}

// upgrades are this build's upgrades, applied in order. A release whose
// configuration an earlier build's would not load adds one here, so an update
// to it migrates the node's configuration and rolls that back with the build.
var upgrades []Upgrade

// UpgradeFile applies this build's upgrades to the configuration file at path,
// writing it whole once all of them applied and only when one changed it. It
// returns the names of the upgrades that changed it. A path that is a symbolic
// link is upgraded where it points, so the link stays as it is.
func UpgradeFile(path string) ([]string, error) { return upgradeFile(path, upgrades) }

func upgradeFile(path string, list []Upgrade) ([]string, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var applied []string
	for _, u := range list {
		out, changed, err := u.Apply(raw)
		if err != nil {
			return nil, fmt.Errorf("upgrade %s: %w", u.Name, err)
		}
		if changed {
			raw = out
			applied = append(applied, u.Name)
		}
	}
	if len(applied) == 0 {
		return nil, nil
	}
	if err := writeWhole(path, raw); err != nil {
		return nil, err
	}
	return applied, nil
}
