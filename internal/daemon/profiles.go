package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// templateFiles reads the node's templates for the management UI: the
// profiles every agent is started from (ADR-0065 point 5, ADR-0146). They are
// read here, not written.
type templateFiles struct {
	nb   nodeBackends
	live orchestrator
}

var _ local.ProfilesAPI = (*templateFiles)(nil)

// templateName is what a profile's file is named by, without .yaml.
var templateName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func (nb nodeBackends) newTemplateFiles(live orchestrator) *templateFiles {
	return &templateFiles{nb: nb, live: live}
}

// Templates lists the templates, each read on its own, so one that would not
// load is shown with why rather than hiding the others.
func (f *templateFiles) Templates() ([]apitypes.TemplateJSON, error) {
	set, err := f.nb.LoadProfiles(f.live())
	if err != nil {
		return nil, err
	}
	out := []apitypes.TemplateJSON{}
	for _, name := range set.Names() {
		r, _ := set.Get(name)
		out = append(out, profileRow(name, r.Profile, nil))
	}
	for _, bad := range set.Failed() {
		out = append(out, profileRow(strings.TrimSuffix(filepath.Base(bad.Path), ".yaml"), bad.Profile, bad.Err))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func profileRow(name string, p core.Profile, err error) apitypes.TemplateJSON {
	row := apitypes.TemplateJSON{Name: name, Backend: p.Backend, Account: p.Account, Model: p.Model, Description: p.Description}
	if err != nil {
		row.Error = err.Error()
	}
	return row
}

// Template reads one template with its text.
func (f *templateFiles) Template(name string) (apitypes.TemplateFileJSON, error) {
	if !templateName.MatchString(name) {
		return apitypes.TemplateFileJSON{}, fmt.Errorf("%w: profile %q", apitypes.ErrNotFound, name)
	}
	o := f.live()
	path := filepath.Join(o.ProfilesDir, name+".yaml")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return apitypes.TemplateFileJSON{}, fmt.Errorf("%w: profile %q", apitypes.ErrNotFound, name)
	}
	if err != nil {
		return apitypes.TemplateFileJSON{}, err
	}
	r, err := f.nb.LoadProfileFile(path, b, o)
	return apitypes.TemplateFileJSON{TemplateJSON: profileRow(name, r.Profile, err), Text: string(b)}, nil
}
