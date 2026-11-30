// Package builtin is the table of backend adapters compiled into this build
// (ADR-0011, ADR-0025). Adding an adapter is one entry here and one package.
package builtin

import (
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Table returns the adapters this build contains.
func Table() backend.Table {
	return backend.Table{claudecode.Name: claudecode.Adapter{}}
}

// ContextReaders are the context readers this build has (ADR-0069 point 1), by
// the name a template's compact.reader gives.
func ContextReaders() map[string]core.ContextReader {
	return map[string]core.ContextReader{claudecode.Format: claudecode.ContextReader{}}
}
