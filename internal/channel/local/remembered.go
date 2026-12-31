package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp/syntax"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// RememberedJSON is an approval the operator asked the gate to remember: the
// tool, and either the input it allows, as a regular expression, or the one
// command it allows.
type RememberedJSON struct {
	Tool  string `json:"tool"`
	Match string `json:"match,omitempty"`
	// Input is the exact input Match allows, when Match allows exactly one;
	// an approval remembers the input it was given, so it nearly always does.
	Input   string          `json:"input,omitempty"`
	Command *action.Command `json:"command,omitempty"`
	// Scope is how much of Command it allows: empty for exactly it, "any"
	// for it with any arguments (ADR-0091).
	Scope string `json:"scope,omitempty"`
}

// RememberedListJSON is the remembered approvals, in the order the gate checks
// them.
type RememberedListJSON struct {
	Rules []RememberedJSON `json:"rules"`
}

// ForgetJSON says whether taking an approval back changed anything.
type ForgetJSON struct {
	Changed bool `json:"changed"`
}

// RememberedRules is the gate's store of remembered approvals, as the
// operator's surface reads and takes them back. Only an approval is taken back:
// a deny, an ask or a rule from the configuration is not reached from here.
type RememberedRules interface {
	Remembered() []gate.Rule
	Forget(tool, match string, cmd *action.Command, scope gate.Scope) (bool, error)
	// Remember adds an approval of exactly this tool with exactly this
	// canonical input; RememberCommands one of each command with scope.
	Remember(tool, canonicalInput string) error
	RememberCommands(tool string, cmds []action.Command, scope gate.Scope) error
}

// RememberJSON is an approval to remember, as an "always" answer would: a tool
// with either the exact input it allows or the one command it allows, with
// that command's scope.
type RememberJSON struct {
	Tool    string          `json:"tool"`
	Input   json.RawMessage `json:"input,omitempty"`
	Command *action.Command `json:"command,omitempty"`
	Scope   string          `json:"scope,omitempty"`
}

// WithRemembered serves the routes that list and take back remembered
// approvals.
func WithRemembered(r RememberedRules) Option { return func(s *Server) { s.remembered = r } }

// FenceRules are the stored deny and ask rules, as the operator's surface reads
// them.
type FenceRules interface {
	Fences() []gate.Rule
}

// FenceJSON is one of the node's deny or ask rules: on which tool, over which
// input. Tool is the action name the gate judges a call under, as an approval
// names it. A tag carries danger groups, not rules (ADR-0114).
type FenceJSON struct {
	Tool   string `json:"tool"`
	Match  string `json:"match,omitempty"`
	Input  string `json:"input,omitempty"`
	Effect string `json:"effect"`
}

// FenceListJSON is every deny and ask rule the gate applies, from the policy
// file, in the order it checks them.
type FenceListJSON struct {
	Rules []FenceJSON `json:"rules"`
}

// WithFences serves the route that lists every deny and ask rule (ADR-0076
// point 2), read afresh from fences.
func WithFences(fences FenceRules) Option {
	return func(s *Server) { s.fences = fences }
}

func (s *Server) registerFences(mux *http.ServeMux) {
	if s.fences == nil {
		return
	}
	mux.HandleFunc("GET /v1/policy/rules", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		out := FenceListJSON{Rules: []FenceJSON{}}
		for _, r := range s.fences.Fences() {
			out.Rules = append(out.Rules, FenceJSON{Tool: r.Tool, Match: r.Match, Input: literalInput(r.Match), Effect: string(r.Effect)})
		}
		writeJSON(w, http.StatusOK, out)
	}))
}

func (s *Server) registerRemembered(mux *http.ServeMux) {
	if s.remembered == nil {
		return
	}
	mux.HandleFunc("GET /v1/policy/remembered", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		out := RememberedListJSON{Rules: []RememberedJSON{}}
		for _, r := range s.remembered.Remembered() {
			out.Rules = append(out.Rules, RememberedJSON{Tool: r.Tool, Match: r.Match, Input: literalInput(r.Match), Command: r.Command, Scope: string(r.Scope)})
		}
		writeJSON(w, http.StatusOK, out)
	}))
	// An approval is added as an "always" answer adds it: exactly one input,
	// or one command with its scope, never a pattern.
	mux.HandleFunc("POST /v1/policy/remembered", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var in RememberJSON
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "an approval names a tool and an input or a command")
			return
		}
		scope, known := gate.ParseScope(in.Scope)
		hasInput := len(in.Input) > 0 && string(in.Input) != "null"
		switch {
		case in.Tool == "":
			writeError(w, http.StatusBadRequest, "name the tool to approve")
			return
		case !known:
			writeError(w, http.StatusBadRequest, `scope: "any" or none`)
			return
		case hasInput && in.Command != nil:
			writeError(w, http.StatusBadRequest, "an approval has an input or a command, not both")
			return
		case !hasInput && in.Command == nil:
			writeError(w, http.StatusBadRequest, "name the approval's input or its command")
			return
		case in.Command == nil && scope != gate.ScopeExact:
			writeError(w, http.StatusBadRequest, "only an approval of a command has a scope")
			return
		}
		var err error
		if in.Command != nil {
			if err := (gate.Rule{Tool: in.Tool, Command: in.Command, Scope: scope, Effect: gate.EffectAllow}).Check(); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			err = s.remembered.RememberCommands(in.Tool, []action.Command{*in.Command}, scope)
		} else {
			var canon string
			if canon, err = action.Canonical(in.Input); err != nil {
				writeError(w, http.StatusBadRequest, "input: "+err.Error())
				return
			}
			err = s.remembered.Remember(in.Tool, canon)
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"remembered": true})
	}))
	// A match and a command are long and hold any character, so they travel
	// in the query, as a sender id does.
	mux.HandleFunc("DELETE /v1/policy/remembered", s.auth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		tool, match, command := q.Get("tool"), q.Get("match"), q.Get("command")
		scope, known := gate.ParseScope(q.Get("scope"))
		var cmd *action.Command
		switch {
		case !known:
			writeError(w, http.StatusBadRequest, `scope: "any" or none`)
			return
		case scope != gate.ScopeExact && command == "":
			writeError(w, http.StatusBadRequest, "only an approval of a command has a scope")
			return
		case tool == "":
			writeError(w, http.StatusBadRequest, "name the tool whose approval to take back")
			return
		case match != "" && command != "":
			writeError(w, http.StatusBadRequest, "an approval has a match or a command, not both")
			return
		case match == "" && command == "":
			writeError(w, http.StatusBadRequest, "name the approval's match or its command")
			return
		case command != "":
			cmd = &action.Command{}
			dec := json.NewDecoder(strings.NewReader(command))
			dec.DisallowUnknownFields()
			if err := dec.Decode(cmd); err != nil {
				writeError(w, http.StatusBadRequest, "command: not a command as the list gives it")
				return
			}
		}
		changed, err := s.remembered.Forget(tool, match, cmd, scope)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, ForgetJSON{Changed: changed})
	}))
}

// literalInput is the one input match allows, when it is anchored at both
// ends and holds no pattern between them; "" otherwise.
func literalInput(match string) string {
	inner, ok := strings.CutPrefix(match, "^")
	if !ok {
		return ""
	}
	if inner, ok = strings.CutSuffix(inner, "$"); !ok {
		return ""
	}
	re, err := syntax.Parse(inner, syntax.Perl)
	if err != nil {
		return ""
	}
	if re = re.Simplify(); re.Op != syntax.OpLiteral || re.Flags&syntax.FoldCase != 0 {
		return ""
	}
	return string(re.Rune)
}

// Fences lists every deny and ask rule.
func (c *Client) Fences(ctx context.Context) (FenceListJSON, error) {
	var out FenceListJSON
	err := c.do(ctx, http.MethodGet, "/v1/policy/rules", nil, http.StatusOK, &out)
	return out, err
}

// Remembered lists the remembered approvals.
func (c *Client) Remembered(ctx context.Context) (RememberedListJSON, error) {
	var out RememberedListJSON
	err := c.do(ctx, http.MethodGet, "/v1/policy/remembered", nil, http.StatusOK, &out)
	return out, err
}

// Remember adds a remembered approval, as an "always" answer would.
func (c *Client) Remember(ctx context.Context, in RememberJSON) error {
	return c.do(ctx, http.MethodPost, "/v1/policy/remembered", in, http.StatusOK, nil)
}

// Forget takes a remembered approval back: of tool, the one with match, or with
// cmd the one for that command with scope.
func (c *Client) Forget(ctx context.Context, tool, match string, cmd *action.Command, scope string) (ForgetJSON, error) {
	q := url.Values{"tool": {tool}}
	if cmd != nil {
		q.Set("command", cmd.Canonical())
		if scope != "" {
			q.Set("scope", scope)
		}
	} else {
		q.Set("match", match)
	}
	var out ForgetJSON
	err := c.do(ctx, http.MethodDelete, "/v1/policy/remembered?"+q.Encode(), nil, http.StatusOK, &out)
	return out, err
}
