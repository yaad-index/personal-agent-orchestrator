// Package launch instantiates named profiles for private working directories.
package launch

import "github.com/yaad-index/personal-agent-orchestrator/internal/config"

// Keep launch callers on the same definitions used by configuration checks.
type Definition = config.Definition
type Set = config.ProfileSet
type Extra = config.Extra
type Locator = config.Locator
type Failure = config.Failure

func Parse(path string) (Definition, error) { return config.ParseDefinition(path) }
func LoadDir(dir string) (*Set, error)      { return LoadDirWithLoader(dir, config.Loader{}) }
func LoadDirWithLoader(dir string, loader config.Loader) (*Set, error) {
	return loader.LoadDefinitions(dir)
}
