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
	Forget(tool, match string, cmd *action.Command) (bool, error)
}

// WithRemembered serves the routes that list and take back remembered
// approvals.
func WithRemembered(r RememberedRules) Option { return func(s *Server) { s.remembered = r } }

func (s *Server) registerRemembered(mux *http.ServeMux) {
	if s.remembered == nil {
		return
	}
	mux.HandleFunc("GET /v1/policy/remembered", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		out := RememberedListJSON{Rules: []RememberedJSON{}}
		for _, r := range s.remembered.Remembered() {
			out.Rules = append(out.Rules, RememberedJSON{Tool: r.Tool, Match: r.Match, Input: literalInput(r.Match), Command: r.Command})
		}
		writeJSON(w, http.StatusOK, out)
	}))
	// A match and a command are long and hold any character, so they travel
	// in the query, as a sender id does.
	mux.HandleFunc("DELETE /v1/policy/remembered", s.auth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		tool, match, command := q.Get("tool"), q.Get("match"), q.Get("command")
		var cmd *action.Command
		switch {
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
		changed, err := s.remembered.Forget(tool, match, cmd)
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

// Remembered lists the remembered approvals.
func (c *Client) Remembered(ctx context.Context) (RememberedListJSON, error) {
	var out RememberedListJSON
	err := c.do(ctx, http.MethodGet, "/v1/policy/remembered", nil, http.StatusOK, &out)
	return out, err
}

// Forget takes a remembered approval back: of tool, the one with match, or with
// cmd the one for that command.
func (c *Client) Forget(ctx context.Context, tool, match string, cmd *action.Command) (ForgetJSON, error) {
	q := url.Values{"tool": {tool}}
	if cmd != nil {
		q.Set("command", cmd.Canonical())
	} else {
		q.Set("match", match)
	}
	var out ForgetJSON
	err := c.do(ctx, http.MethodDelete, "/v1/policy/remembered?"+q.Encode(), nil, http.StatusOK, &out)
	return out, err
}
