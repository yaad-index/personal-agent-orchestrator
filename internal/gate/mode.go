package gate

import (
	"context"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// ViaMode is how an action the agent's permission mode decided is marked: never
// "operator", so a mode's allow never counts as the operator's answer
// (ADR-0094 point 2).
const ViaMode = "mode"

// ViaPao is how a call of pao's own tool at the agent's hook is marked: passed
// there, as pao decides it again as its own act.
const ViaPao = "pao"

// mode is the agent's permission mode for this call (ADR-0094), which reaches
// every action, the agent's own and pao's alike (ADR-0105 point 3): ask where
// no mode is configured.
func (g *Gate) mode(req Request) core.Mode {
	if g.Mode == nil {
		return core.ModeAsk
	}
	return core.Narrowest(g.Mode(req.Agent))
}

// reads reports whether the action only reads (ADR-0090): a shell line of
// plain reads, or a tool a rule reads as a read that does not fetch this
// network's own addresses. It is what an agent in plan mode may do.
func (g *Gate) reads(ctx context.Context, req Request, act action.Action) bool {
	if req.Tool == action.ShellTool {
		return act.Refused == nil && action.ReadsOnly(act.Commands)
	}
	return g.Policy.Reads(req.Tool, act.Input) && g.onThisNetwork(ctx, req.Tool, act.Input) == ""
}

// planReaches reports whether plan mode reaches tool, as it did before every
// action carried a level (ADR-0105 point 2 leaves plan unchanged): the agent's
// own actions and pao's tools on files, not pao's other acts, its exec tool
// ("pao.exec") among them, which are gated by their level as in ask mode.
func planReaches(tool string) bool {
	if _, file := fileTools[tool]; file {
		return true
	}
	return !strings.HasPrefix(tool, "pao.")
}

// planRefuses is the decision on an agent in plan mode's action that is not a
// read (ADR-0094 point 2).
func planRefuses() Decision {
	return Decision{Via: ViaMode, Reason: "the agent runs in plan mode, where only a read runs"}
}

// byMode is the decision on an action the agent's mode runs with no question
// (ADR-0105 point 2).
func byMode(mode core.Mode) Decision {
	return Decision{Allow: true, Via: ViaMode, Reason: "the agent runs in " + string(mode) + " mode"}
}

// atSSH splits a line's words at its first ssh: those before it, run on this
// node, and those after it, which may be sent to another host.
func atSSH(line string) (here, there []string) {
	ws := words(line)
	for i, w := range ws {
		if filepath.Base(w) == "ssh" {
			return ws[:i], ws[i+1:]
		}
	}
	return ws, nil
}

// local reports whether c runs on this node.
func local(c action.Command) bool {
	return c.Host == "" && c.User == "" && len(c.Hops) == 0
}

// words are the words of a shell line's text, split at blanks and at the
// shell's operators and quotes.
func words(line string) []string {
	return strings.FieldsFunc(line, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(";|&()<>{}`'\"$=\\", r)
	})
}
