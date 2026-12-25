// Package builtin is the table of backend adapters compiled into this build
// (ADR-0011, ADR-0025). Adding an adapter is one entry here and one package:
// this is the one place outside an adapter's package that names a backend
// (ADR-0077), and everything else a backend brings is reached through the
// table.
package builtin

//go:generate go test -count=1 -run TestRuntimeComparison -args -write-comparison

import (
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
)

// Table returns the adapters this build contains.
func Table() backend.Table {
	return backend.Table{
		claudecode.Name: claudecode.Adapter{},
		codex.Name:      codex.Adapter{},
	}
}
