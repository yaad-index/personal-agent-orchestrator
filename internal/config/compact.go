package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// checkCompactHowTo checks a template's compact how-to (ADR-0069 point 1): none,
// or a reader this build has, a window and a command. A reader reads one
// transcript format, so the template's transcript must be in it.
func checkCompactHowTo(p core.Profile) error {
	readers := builtin.Table().ContextReaders()
	if err := p.Compact.Validate(slices.Sorted(maps.Keys(readers))); err != nil {
		return fmt.Errorf("compact: %w", err)
	}
	if !p.Compact.Set() {
		return nil
	}
	if f := readers[p.Compact.Reader].Format(); p.Transcript.Format != f {
		return fmt.Errorf("compact: reader %q reads a %q transcript, but transcript.format is %q", p.Compact.Reader, f, p.Transcript.Format)
	}
	return nil
}

// checkCompact checks an agent's compact how-to and policy (ADR-0069 points 1
// and 2). A policy on an agent whose template cannot be compacted is refused
// here, when the agent is loaded or saved, not when it would first apply.
func checkCompact(p core.Profile) error {
	if err := checkCompactHowTo(p); err != nil {
		return err
	}
	if err := p.CompactPolicy.Validate(); err != nil {
		return fmt.Errorf("compact_policy: %w", err)
	}
	if p.CompactPolicy.Set() && !p.Compact.Set() {
		return errors.New("compact_policy is set, but the template cannot be compacted: give the template compact.reader, compact.window and compact.command, or drop the policy")
	}
	return nil
}
