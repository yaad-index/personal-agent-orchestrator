package nodeadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// The kinds of a node-root agent's acts on the proxied MCP servers (ADR-0138
// point 1), each its own action at the gate.
const (
	KindCreateMCPUpstream = "create_mcp_upstream"
	KindEditMCPUpstream   = "edit_mcp_upstream"
	KindRemoveMCPUpstream = "remove_mcp_upstream"
)

// UpstreamHistory remembers where the name of a proxied server removed through
// the node tools last pointed, so a later create under that name shows the gate
// the move (ADR-0138 point 4).
type UpstreamHistory interface {
	// LastURL is the URL the removed server name last pointed to.
	LastURL(name string) (string, bool)
	// Removed records that name, pointing to url, was removed by maker.
	Removed(name, url, maker string) error
	// Forget drops what is recorded of name, once a create under it is
	// written: where it pointed before that create is no longer where it
	// last pointed.
	Forget(name string) error
}

// Repoint is what the gate is shown of a change to where a proxied server's
// name points, and of everything that follows the name there (ADR-0138 point
// 4). It is shown for a create, for an edit that changes the URL, and for a
// remove.
type Repoint struct {
	// Server is the server's name.
	Server string `json:"server"`
	// OldURL is the URL the name points to now, or last pointed to before it
	// was removed; empty when it never pointed anywhere this node knows of.
	OldURL string `json:"old_url,omitempty"`
	// OldURLUnknown says the name may have pointed somewhere this node did
	// not record, as when it was removed by hand.
	OldURLUnknown bool `json:"old_url_unknown,omitempty"`
	// NewURL is the URL the name will point to; empty for a remove.
	NewURL string `json:"new_url,omitempty"`
	// FollowsName are the grants and standing rules keyed on the name that
	// will reach NewURL, one line each.
	FollowsName []string `json:"follows_name"`
	// Binding is the credential the entry will present at NewURL, by name
	// only; Header is the header it goes in.
	Binding string `json:"binding,omitempty"`
	Header  string `json:"header,omitempty"`
	// DroppedBinding is the binding the entry had and loses, because the URL
	// changed and the edit did not restate it, or the entry is removed.
	DroppedBinding string `json:"dropped_binding,omitempty"`
}

// String is the repoint as the operator is told of it in plain text.
func (r Repoint) String() string {
	var b strings.Builder
	old := r.OldURL
	switch {
	case old == "" && r.OldURLUnknown:
		old = "(not known: it was not removed through the node tools)"
	case old == "":
		old = "(none)"
	}
	nw := r.NewURL
	if nw == "" {
		nw = "(removed)"
	}
	fmt.Fprintf(&b, "MCP server %s: %s -> %s", r.Server, old, nw)
	if r.Binding != "" {
		h := r.Header
		if h == "" {
			h = "Authorization (Bearer)"
		}
		fmt.Fprintf(&b, "\n  binding: %s, in header %s", r.Binding, h)
	}
	if r.DroppedBinding != "" {
		fmt.Fprintf(&b, "\n  binding dropped: %s", r.DroppedBinding)
	}
	if len(r.FollowsName) == 0 {
		b.WriteString("\n  nothing else is keyed on the name")
	}
	for _, f := range r.FollowsName {
		fmt.Fprintf(&b, "\n  follows the name: %s", f)
	}
	return b.String()
}

// WriteMCPUpstream creates, edits or removes the URL upstream name at the
// asking of a node-root agent (ADR-0138). def is the whole entry for a create
// or an edit, and empty for a remove; an edit replaces the entry, so a binding
// it does not restate is dropped (point 4).
//
// It is refused unless who carries a node-root tag, for an entry or change
// ADR-0138 keeps the operator's (points 5 to 7), and for a binding to a
// credential the operator has not marked bindable, or one a task may name or
// another server holds (point 3). The binding names a credential, never holds
// one (point 2). Every create, every edit that changes the URL and every
// remove shows the gate where the name pointed, where it will point, the
// grants and standing rules keyed on the name, and the binding and its header
// (point 4). The change is then written as every node change is: gated, logged
// with its maker, and only once allowed (point 8). MCP servers are taken at
// start, so the outcome says the change takes effect at next restart, which is
// its own act.
func (s *Service) WriteMCPUpstream(ctx context.Context, who access.Subject, edit config.Edit, name, def string) (Outcome, error) {
	kind := map[config.Edit]string{config.Create: KindCreateMCPUpstream, config.Replace: KindEditMCPUpstream, config.Remove: KindRemoveMCPUpstream}[edit]
	if kind == "" {
		return Outcome{}, fmt.Errorf("%w: unknown edit %q", ErrInvalid, edit)
	}
	if err := s.mayAsk(who, kind); err != nil {
		return Outcome{}, err
	}
	if err := s.reaches(who, config.NodeRoot, []string{"it changes the proxied MCP servers"}); err != nil {
		return Outcome{}, err
	}
	var repoint *Repoint
	out, err := s.write(ctx, who, kind, config.AgentMCPUpstreamChange(edit, name, def), func(p *config.Proposal) (map[string]any, error) {
		r, err := s.judgeUpstream(p, edit, name)
		if err != nil || r == nil {
			return nil, err
		}
		repoint = r
		return map[string]any{"repoint": *r}, nil
	})
	if err != nil {
		return out, err
	}
	if edit == config.Remove && repoint != nil && repoint.OldURL != "" && s.UpstreamHistory != nil {
		if err := s.UpstreamHistory.Removed(name, repoint.OldURL, who.String()); err != nil {
			s.log().Warn("the URL of a removed MCP server was not recorded", "server", name, "err", err)
		}
	}
	// A written create ends what was recorded of the name: a later removal
	// not made through these tools must show the gate an unknown earlier URL,
	// not the one before this create. A refused or denied create returned
	// above and keeps the record.
	if edit == config.Create && !out.Unchanged && s.UpstreamHistory != nil {
		if err := s.UpstreamHistory.Forget(name); err != nil {
			s.log().Warn("the recorded URL of a recreated MCP server was not cleared", "server", name, "err", err)
		}
	}
	return out, nil
}

// judgeUpstream checks a proposed change to the upstream name against the
// configuration as loaded, and says what of it the gate must see.
func (s *Service) judgeUpstream(p *config.Proposal, edit config.Edit, name string) (*Repoint, error) {
	old, had := p.Before.Orchestrator.Upstream(name)
	nw, has := p.After.Orchestrator.Upstream(name)
	// The structural refusals were made on the file as written; they are
	// made again on the configuration as loaded, so nothing a load adds
	// slips past them.
	if had {
		if err := config.AgentMayManage(old); err != nil {
			return nil, fmt.Errorf("MCP server %q %w: %v", name, config.ErrOperatorUpstream, err)
		}
	}
	if has {
		if err := config.AgentMayManage(nw); err != nil {
			return nil, fmt.Errorf("the new entry for %q %w: %v", name, config.ErrOperatorUpstream, err)
		}
		// An agent's binding is checked against the operator's marks.
		// Leaving an operator's binding as it was, on the same endpoint, is
		// not a binding the agent makes.
		kept := had && old.URL == nw.URL && old.Secret == nw.Secret && old.CredentialEnv == nw.CredentialEnv
		if binding(nw) != "" && !kept {
			if err := p.Before.Orchestrator.CheckMCPBinding(nw); err != nil {
				return nil, fmt.Errorf("binding %s to MCP server %q: %w", binding(nw), name, err)
			}
		}
	}
	tools := slices.Sorted(maps.Keys(old.Tools))
	for t := range nw.Tools {
		if !slices.Contains(tools, t) {
			tools = append(tools, t)
		}
	}
	slices.Sort(tools)
	switch {
	case edit == config.Create:
		r := &Repoint{Server: name, NewURL: nw.URL, Binding: binding(nw), Header: header(nw)}
		if s.UpstreamHistory != nil {
			r.OldURL, _ = s.UpstreamHistory.LastURL(name)
		}
		r.OldURLUnknown = r.OldURL == ""
		// What is keyed on the name now is what reaches the new endpoint;
		// the candidate's own changes (none outside mcp_upstreams) are the
		// same on both sides.
		r.FollowsName = config.FollowsName(p.After, name, tools)
		return r, nil
	case edit == config.Remove:
		return &Repoint{Server: name, OldURL: old.URL, FollowsName: config.FollowsName(p.After, name, tools), DroppedBinding: binding(old)}, nil
	case old.URL != nw.URL:
		r := &Repoint{Server: name, OldURL: old.URL, NewURL: nw.URL, Binding: binding(nw), Header: header(nw),
			FollowsName: config.FollowsName(p.After, name, tools)}
		if binding(old) != "" && binding(nw) == "" {
			r.DroppedBinding = binding(old)
		}
		return r, nil
	}
	return nil, nil
}

// binding is an upstream's credential binding, by name, empty for none.
func binding(u config.MCPUpstream) string {
	switch {
	case u.Secret != "":
		return "secret " + u.Secret
	case u.CredentialEnv != "":
		return "credential_env " + u.CredentialEnv
	}
	return ""
}

// header is the header an upstream's binding goes in, empty for none or the
// default.
func header(u config.MCPUpstream) string {
	if binding(u) == "" {
		return ""
	}
	return u.Header
}

// FileHistory is an UpstreamHistory kept as a small document in the state
// directory.
type FileHistory struct {
	Path string

	mu sync.Mutex
}

type removedUpstream struct {
	URL     string    `json:"url"`
	By      string    `json:"by"`
	Removed time.Time `json:"removed"`
}

func (h *FileHistory) read() (map[string]removedUpstream, error) {
	b, err := os.ReadFile(h.Path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]removedUpstream{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]removedUpstream{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", h.Path, err)
	}
	return m, nil
}

// LastURL implements UpstreamHistory. A document that does not read knows
// nothing, which the gate is told as an unknown earlier URL.
func (h *FileHistory) LastURL(name string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, err := h.read()
	if err != nil {
		return "", false
	}
	r, ok := m[name]
	return r.URL, ok && r.URL != ""
}

// Removed implements UpstreamHistory.
func (h *FileHistory) Removed(name, url, maker string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, err := h.read()
	if err != nil {
		m = map[string]removedUpstream{}
	}
	m[name] = removedUpstream{URL: url, By: maker, Removed: time.Now().UTC()}
	return statefile.Write(h.Path, m)
}

// Forget implements UpstreamHistory.
func (h *FileHistory) Forget(name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, err := h.read()
	if err != nil {
		return err
	}
	if _, ok := m[name]; !ok {
		return nil
	}
	delete(m, name)
	return statefile.Write(h.Path, m)
}
