package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

// ADR-0065 point 2 makes carrying a tag confer its bundle's tools, where an
// agent reached a tool only by a grant before. Turning that on must never
// change who reaches what unseen (point 14), so a node converts once: each
// agent's tool-tag grant becomes the tag on the agent, and every tag an agent
// previously carried that would now confer tools is listed and refused
// until the operator confirms or renames it. The marker file records that the
// conversion was done; carrying confers only on a node that has it.

// ConferralMarker is the file in the state directory that records the
// conversion (ADR-0065 point 14).
const ConferralMarker = "tags-0065"

// Conferral is what turning conferral on would change, found before anything
// is changed.
type Conferral struct {
	// Convert are the agents' tool-tag grants that become tags on them, by
	// agent: the agent keeps exactly the tools the grant gave it.
	Convert map[string][]string
	// Collisions are tags an agent carries that would newly confer a
	// bundle's tools, as "<agent>:<tag>".
	Collisions []string
	// Refused are grants that cannot be converted, each with why.
	Refused []string
	// Drop are the agents' tool-tag grants the conversion removes: each is a
	// tag on its agent afterwards.
	Drop []grants.Entry
}

// Clean says there is nothing to convert, confirm or resolve.
func (c Conferral) Clean() bool {
	return len(c.Drop) == 0 && len(c.Collisions) == 0 && len(c.Refused) == 0
}

// Problems lists grants and tag collisions requiring operator attention.
func (c Conferral) Problems() []string {
	out := slices.Clone(c.Refused)
	for _, col := range c.Collisions {
		out = append(out, fmt.Sprintf("%s: carrying the tag would now give the tools of its bundle, which nothing granted before", col))
	}
	return out
}

// PlanConferral finds what turning conferral on would change for cfg, given
// the grants stored in the state directory.
func PlanConferral(cfg *Config) (Conferral, error) {
	o := cfg.Orchestrator
	var doc grants.Document
	path := filepath.Join(o.StateDir, "grants.json")
	switch b, err := os.ReadFile(path); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return Conferral{}, err
	default:
		if err := json.Unmarshal(b, &doc); err != nil {
			return Conferral{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	// No agent is listed in configuration (ADR-0146), so no grant converts to
	// a tag it carries: each agent's tool grant is refused with its fix.
	c := Conferral{Convert: map[string][]string{}}
	for _, e := range doc.Grants {
		agent, ok := strings.CutPrefix(e.Subject, "agent:")
		if !ok || e.Kind != "tool" {
			continue
		}
		if e.Name != "" {
			c.Refused = append(c.Refused, fmt.Sprintf("agent:%s reaches the tool %s by name; an agent now reaches a tool only by a tag it carries: put the tool in a tag's bundle and the tag on the agent, or revoke the grant", agent, e.Name))
			continue
		}
		c.Refused = append(c.Refused, fmt.Sprintf("agent:%s reaches tag %s; an agent now reaches a tool only by a tag it carries: start it with the tag, or revoke the grant (pao access revoke agent:%s --tool-tag %s)", agent, e.Tag, agent, e.Tag))
	}
	for a := range c.Convert {
		sort.Strings(c.Convert[a])
	}
	sort.Strings(c.Refused)
	return c, nil
}
