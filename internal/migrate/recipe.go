// Package migrate converts a node from recipes to profiles (ADR 0136): it
// turns each recipe into a profile, rewrites what named a recipe or matched
// one by tags, indexes the harvests by profile, and switches once, keeping a
// backup the node can be rolled back from.
package migrate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// recipe is one recipe file as the node read it before ADR 0136.
type recipe struct {
	Name        string       `yaml:"name"`
	Description string       `yaml:"description"`
	Profile     core.Profile `yaml:"profile"`
	Tags        []string     `yaml:"tags"`
	Transcript  struct {
		Path string `yaml:"path"`
	} `yaml:"transcript"`
	Levels        core.Levels        `yaml:"levels"`
	Budget        core.BudgetRule    `yaml:"budget"`
	MessagePrefix string             `yaml:"message_prefix"`
	CompactPolicy core.CompactPolicy `yaml:"compact_policy"`
	Account       string             `yaml:"account"`
	ShareLogin    bool               `yaml:"share_login,omitempty"`
	Workdir       struct {
		Git   *core.GitSource   `yaml:"git"`
		Files map[string]string `yaml:"files"`
	} `yaml:"workdir"`
	Tools []string `yaml:"tools"`

	file string
}

// recipeFiles are the recipe files under dir as the node loaded them: *.yaml
// in it and in each directory in it not starting with a dot, sorted.
func recipeFiles(dir string) ([]string, error) {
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

// readRecipe reads one recipe file. A recipe is named by its file.
func readRecipe(path string) (recipe, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return recipe{}, err
	}
	var r recipe
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil {
		return recipe{}, fmt.Errorf("%s: %s", path, strings.TrimSpace(err.Error()))
	}
	r.file = path
	want := strings.TrimSuffix(filepath.Base(path), ".yaml")
	if r.Name == "" {
		r.Name = want
	}
	if r.Name != want {
		return recipe{}, fmt.Errorf("%s: name %q is not the file's name %q", path, r.Name, want)
	}
	return r, nil
}

// profile is the recipe's effective settings as a profile: the runtime and the
// workdir settings, with the recipe's account over the template's. Nothing
// about the recipe's tags comes with it, as the profile carries none.
func (r recipe) profile() core.Profile {
	p := r.Profile
	p.Name, p.Tags = "", nil
	p.Description = r.Description
	if r.Account != "" {
		p.Account = r.Account
	}
	p.Levels, p.Budget, p.MessagePrefix, p.CompactPolicy = r.Levels, r.Budget, r.MessagePrefix, r.CompactPolicy
	if r.Transcript.Path != "" {
		p.Transcript.Path = r.Transcript.Path
	}
	p.ShareLogin = r.ShareLogin
	p.LaunchTools = slices.Clone(r.Tools)
	p.Fresh = core.WorkdirSource{Git: r.Workdir.Git, Files: r.Workdir.Files}
	return p
}

// settings is a profile as a map of its non-empty settings. What the
// empty-value pruning would lose is put back as written: the built-in tool
// policy (an explicit empty list, or all, differs from none given) and the
// files of the fresh workdir (a zero-byte file is still a file).
func settings(p core.Profile) (map[string]any, error) {
	b, err := yaml.Marshal(p)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m, _ = prune(m).(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	delete(m, "tools")
	if p.Tools.Set() {
		t := map[string]any{}
		switch {
		case p.Tools.All:
			t["disable"] = "all"
		case p.Tools.Disable != nil:
			t["disable"] = stringList(*p.Tools.Disable)
		}
		if p.Tools.Keep != nil {
			t["keep"] = stringList(*p.Tools.Keep)
		}
		m["tools"] = t
	}
	if len(p.Fresh.Files) > 0 {
		fresh, _ := m["workdir_source"].(map[string]any)
		if fresh == nil {
			fresh = map[string]any{}
			m["workdir_source"] = fresh
		}
		files := map[string]any{}
		for k, v := range p.Fresh.Files {
			files[k] = v
		}
		fresh["files"] = files
	}
	return m, nil
}

func stringList(l []string) []any {
	out := make([]any, 0, len(l))
	for _, s := range l {
		out = append(out, s)
	}
	return out
}

// render is a profile as the YAML of its settings, and as the same settings
// in a map, which is how two profiles are compared.
func render(p core.Profile) ([]byte, map[string]any, error) {
	m, err := settings(p)
	if err != nil {
		return nil, nil, err
	}
	out, err := yaml.Marshal(m)
	return out, m, err
}

// prune drops the empty values from v, so a profile is written with what it
// sets, and a setting left empty and one left out compare equal.
func prune(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if e = prune(e); isEmpty(e) {
				delete(x, k)
			} else {
				x[k] = e
			}
		}
		return x
	case []any:
		out := make([]any, 0, len(x))
		for _, e := range x {
			out = append(out, prune(e))
		}
		return out
	}
	return v
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case int:
		return x == 0
	case float64:
		return x == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// sameSettings reports whether the profile file at path sets what want sets.
// The file is read as a profile and held to the same form as want, so what is
// written explicitly compares as it is loaded.
func sameSettings(path string, want map[string]any) (bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var have core.Profile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&have); err != nil && !errors.Is(err, io.EOF) {
		return false, nil
	}
	have.Name = ""
	m, err := settings(have)
	if err != nil {
		return false, nil
	}
	return reflect.DeepEqual(m, want), nil
}

// covers reports whether the recipe's tags include every one of tags, as a
// recipe was a candidate for a task before ADR 0136 (ADR 0107).
func covers(recipeTags, tags []string) bool {
	for _, t := range tags {
		if !slices.Contains(recipeTags, t) {
			return false
		}
	}
	return true
}
