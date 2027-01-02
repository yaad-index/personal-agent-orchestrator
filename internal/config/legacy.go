package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// LegacyLaunchRemoved is the diagnostic for a setting or reference to the sources
// ADR 0136 removed. It names the command that converts them.
const LegacyLaunchRemoved = "legacy launch definitions were removed (ADR 0136): run `pao config migrate-profiles <config>` to convert them to profiles"

// staleHint adds the migration diagnostic to a decode error that is a
// retired setting, which the strict decoder reports only as an unknown field.
func staleHint(msg string) string {
	if strings.Contains(msg, "field user_behind_proxy not found") {
		return msg + "; replace ui.user_behind_proxy with ui.user_trusted_proxies listing the direct proxy addresses (ADR-0162)"
	}
	if strings.Contains(msg, "field recipes_dir not found") {
		return msg + "; " + LegacyLaunchRemoved
	}
	return msg
}

// DropLegacyDir removes the top-level retired directory setting from the orchestrator
// config text b. It returns the text without the key, the directory it named
// and whether it was there. Comments elsewhere are kept.
func DropLegacyDir(b []byte) (out []byte, dir string, found bool, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, "", false, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return b, "", false, nil
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "recipes_dir" {
			dir = m.Content[i+1].Value
			m.Content = append(m.Content[:i:i], m.Content[i+2:]...)
			found = true
			break
		}
	}
	if !found {
		return b, "", false, nil
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, "", false, err
	}
	if err := enc.Close(); err != nil {
		return nil, "", false, err
	}
	return buf.Bytes(), dir, true, nil
}

// LoadLegacy loads the orchestrator config at path as Load does, but accepts
// the retired directory setting a node set before ADR 0136, so the migration can read a
// node that has not been converted. It also returns the directory the node's
// sources are in: the key's directory resolved against the config, or the historical default
// under the state directory as the default was.
func (ld Loader) LoadLegacy(path string) (*Config, string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	out, dir, found, err := DropLegacyDir(b)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", path, err)
	}
	if found {
		overlay := map[string][]byte{}
		for k, v := range ld.overlay {
			overlay[k] = v
		}
		overlay[path] = out
		ld.overlay = overlay
	}
	cfg, err := ld.load(path, nil)
	if err != nil {
		return nil, "", err
	}
	switch {
	case dir == "":
		dir = filepath.Join(cfg.Orchestrator.StateDir, "recipes")
	case !filepath.IsAbs(dir):
		dir = filepath.Join(filepath.Dir(path), dir)
	}
	return cfg, dir, nil
}
