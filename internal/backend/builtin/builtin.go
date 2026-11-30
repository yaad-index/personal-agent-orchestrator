// Package builtin is the table of backend adapters compiled into this build
// (ADR-0011, ADR-0025). Adding an adapter is one entry here and one package.
package builtin

import (
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
)

// Table returns the adapters this build contains.
func Table() backend.Table {
	return backend.Table{claudecode.Name: claudecode.Adapter{}}
}

// ContextReaders maps each context reader this build has (ADR-0069 point 1) to
// the transcript format it reads usage from.
func ContextReaders() map[string]string {
	return map[string]string{claudecode.Format: claudecode.Format}
}
