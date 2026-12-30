package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
)

// templateFiles reads the node's templates for the management UI: the
// profiles every agent is started from (ADR-0065 point 5, ADR-0146). They are
// read here, not written.
type templateFiles struct {
	nb  nodeBackends
	dir string
}

var _ local.ProfilesAPI = (*templateFiles)(nil)

// templateName is what a template's file is named by, without .yaml.
var templateName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func (nb nodeBackends) newTemplateFiles(dir string) *templateFiles {
	return &templateFiles{nb: nb, dir: dir}
}

// Templates lists the templates, each read on its own, so one that would not
// load is shown with why rather than hiding the others.
func (f *templateFiles) Templates() ([]local.TemplateJSON, error) {
	files, err := filepath.Glob(filepath.Join(f.dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	out := make([]local.TemplateJSON, 0, len(files))
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		out = append(out, f.templateView(strings.TrimSuffix(filepath.Base(file), ".yaml"), b))
	}
	return out, nil
}

// Template reads one template with its text.
func (f *templateFiles) Template(name string) (local.TemplateFileJSON, error) {
	if !templateName.MatchString(name) {
		return local.TemplateFileJSON{}, fmt.Errorf("%w: template %q", local.ErrNotFound, name)
	}
	b, err := os.ReadFile(filepath.Join(f.dir, name+".yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return local.TemplateFileJSON{}, fmt.Errorf("%w: template %q", local.ErrNotFound, name)
	}
	if err != nil {
		return local.TemplateFileJSON{}, err
	}
	return local.TemplateFileJSON{TemplateJSON: f.templateView(name, b), Text: string(b)}, nil
}

func (f *templateFiles) templateView(name string, b []byte) local.TemplateJSON {
	t, err := f.nb.ParseTemplate(b)
	if err != nil {
		return local.TemplateJSON{Name: name, Error: err.Error()}
	}
	return local.TemplateJSON{Name: name, Backend: t.Backend, Account: t.Account}
}
