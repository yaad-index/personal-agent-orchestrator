package core

import (
	"context"
	"time"
)

// AgentRuntime is the node's session interface (ADR-0122). Launch takes the
// resolved profile: the node delivers skills and supplies the adapter with
// configuration, account, model, memory and grants before starting a session.
// Deliver handles both ordinary messages and tasks. Output goes to the same
// transcript consumers on launch and adoption.
//
// The caller owns lifecycle policy (ADR-0121). Stop and end both use Kill,
// restart goes back through the normal launch path, and only end retires the
// agent's record. Adoption follows a known live session without launching it.
type AgentRuntime interface {
	Launcher
	Deliverer
	SessionControl
	SessionContext
	Output() SessionOutput
	WatchMenus(ctx context.Context, p Profile, interval time.Duration, stalled func() bool, stop func(context.Context) error)
}

// SessionControl operates on the running process, never its durable record.
// A failed liveness probe need not establish either Alive or Gone.
type SessionControl interface {
	Kill(ctx context.Context, p Profile) error
	Alive(ctx context.Context, agent string) bool
	Gone(ctx context.Context, agent string) bool
	Sessions(ctx context.Context) ([]string, error)
}

// SessionContext lets the compactor check readiness, hold ordinary input
// and type the profile's command. Pane is never a source of agent output.
type SessionContext interface {
	Pane(ctx context.Context, agent string) (string, error)
	Hold(agent string) (release func())
	Type(ctx context.Context, agent, text string) error
}

// SessionOutput follows the profile's transcript from the live tail. Follow
// is idempotent. Stop detaches the reader without killing the session.
type SessionOutput interface {
	Follow(p Profile)
	Stop(agent string)
}
