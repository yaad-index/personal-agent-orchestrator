package config

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RecipeFiles are the recipe files under dir, as the node loads them: *.yaml
// in it, and in each directory in it not starting with
// '.', sorted. A directory that does not exist holds none.
func RecipeFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		switch {
		case e.IsDir() && !strings.HasPrefix(e.Name(), "."):
			sub, err := filepath.Glob(filepath.Join(dir, e.Name(), "*.yaml"))
			if err != nil {
				return nil, err
			}
			files = append(files, sub...)
		case !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml"):
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}
