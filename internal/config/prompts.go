package config

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// promptKeys are the named terminal keys a template's prompt may send; any
// other key is one letter or digit. A prompt answers a menu, so it moves and
// confirms: it never types a line of text into the agent.
var promptKeys = []string{"Enter", "Escape", "Tab", "Space", "Up", "Down", "Left", "Right", "Home", "End", "PageUp", "PageDown"}

var promptChar = regexp.MustCompile(`^[A-Za-z0-9]$`)

// checkPrompts checks a template's start-up prompts (ADR-0065 point 15) and
// how its backend's menus look (ADR-0067 point 2).
func checkPrompts(p core.Profile) error {
	if p.Blocking != "" {
		if _, err := regexp.Compile(p.Blocking); err != nil {
			return fmt.Errorf("blocking: %w", err)
		}
	}
	ps := p.Prompts
	for i, q := range ps {
		at := fmt.Sprintf("prompts[%d]", i)
		switch {
		case q.About == "":
			return fmt.Errorf("%s: about names the question, for the log", at)
		case q.Match == "":
			return fmt.Errorf("%s: match is required: what the pane shows while the question is asked", at)
		case len(q.Keys) == 0 || len(q.Keys) > 10:
			return fmt.Errorf("%s: keys must be 1 to 10 keys", at)
		case q.Tries < 0 || q.Tries > 10:
			return fmt.Errorf("%s: tries must be 0 to 10", at)
		}
		if _, err := regexp.Compile(q.Match); err != nil {
			return fmt.Errorf("%s: match: %w", at, err)
		}
		for _, k := range q.Keys {
			if !slices.Contains(promptKeys, k) && !promptChar.MatchString(k) {
				return fmt.Errorf("%s: key %q is not a key: name one of %v, or one letter or digit", at, k, promptKeys)
			}
		}
	}
	return nil
}
