package daemon

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

// grantsFile is the stored document of the access matrix's grants, in the state
// directory.
const grantsFile = "grants.json"

// grantsAPI is the operator's administration of the access matrix
// (adminapi.GrantsAPI). A grant may name an agent that does not exist yet, such as a
// agent still to be spawned.
type grantsAPI struct {
	removed func(subject, tag string) error
	store   *grants.Store
	// changed, when set, is told that the grants changed, so what is offered to
	// connected subjects follows them. It runs in the background: a grant takes
	// effect when it is stored, not when everyone has heard of it.
	changed func(context.Context)
}

// refreshTimeout bounds telling connected subjects about a grant change, which
// lists the upstream servers' tools.
const refreshTimeout = 30 * time.Second

func (a grantsAPI) Grants(_ context.Context, subject string) (apitypes.GrantsJSON, error) {
	var only access.Subject
	if subject != "" {
		s, err := access.ParseSubject(subject)
		if err != nil {
			return apitypes.GrantsJSON{}, translated{apitypes.ErrBadRequest, err}
		}
		only = s
	}
	d := a.store.Document()
	out := apitypes.GrantsJSON{Version: d.Version, Grants: make([]apitypes.GrantJSON, 0, len(d.Grants))}
	for _, e := range d.Grants {
		if subject != "" && e.Subject != only.String() {
			continue
		}
		out.Grants = append(out.Grants, apitypes.GrantJSON(e))
	}
	return out, nil
}

// AddGrant adds a grant. An agent reaches a tool only by a tag it carries
// (ADR-0065 point 2), so a tool grant to an agent is refused, with what to do
// instead; a person's grants to tools stay (point 3).
func (a grantsAPI) AddGrant(_ context.Context, g apitypes.GrantJSON) (apitypes.GrantChangeJSON, error) {
	if agent, ok := strings.CutPrefix(g.Subject, "agent:"); ok && g.Kind == string(access.ResourceTool) {
		what := "tag " + g.Tag
		if g.Name != "" {
			what = "a tag whose bundle holds the tool " + g.Name
		}
		return apitypes.GrantChangeJSON{}, translated{apitypes.ErrBadRequest, fmt.Errorf("an agent reaches a tool by a tag it carries, not by a grant: put %s on agent %s", what, agent)}
	}
	return a.change(g, a.store.Add)
}

func (a grantsAPI) RemoveGrant(_ context.Context, g apitypes.GrantJSON) (apitypes.GrantChangeJSON, error) {
	out, err := a.change(g, a.store.Remove)
	if err == nil && out.Changed && a.removed != nil && g.Kind == string(access.ResourceAgent) && g.Tag != "" {
		err = a.removed(g.Subject, g.Tag)
	}
	return out, err
}

func (a grantsAPI) change(g apitypes.GrantJSON, f func(access.Grant) (bool, error)) (apitypes.GrantChangeJSON, error) {
	grant, err := grants.Entry(g).Grant()
	if err != nil {
		return apitypes.GrantChangeJSON{}, translated{apitypes.ErrBadRequest, err}
	}
	changed, err := f(grant)
	if err == nil && changed && a.changed != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
			defer cancel()
			a.changed(ctx)
		}()
	}
	return apitypes.GrantChangeJSON{Changed: changed}, err
}
