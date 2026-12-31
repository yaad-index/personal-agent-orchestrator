package apitypes

import (
	"errors"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
)

// Errors a TempAPI returns, which the server turns into status codes. The
// implementation wraps its own errors in these.
var (
	// ErrNotFound is a 404: no such agent, profile or harvest.
	ErrNotFound = errors.New("not found")
	// ErrConflict is a 409: the name is taken, or its files are still there.
	ErrConflict = errors.New("conflict")
	// ErrBadRequest is a 400.
	ErrBadRequest = errors.New("bad request")
	// ErrNotReady is a 502: the agent was created but did not become ready.
	ErrNotReady = errors.New("agent not ready")
	// ErrForbidden is a 403.
	ErrForbidden = errors.New("forbidden")
	// ErrBusy is a 429: the node is doing as much of this as it allows.
	ErrBusy = errors.New("busy")
)

// AgentJSON is one agent as listed.
type AgentJSON struct {
	Name         string    `json:"name"`
	Profile      string    `json:"profile"`
	Channel      string    `json:"channel"`
	State        string    `json:"state"`
	Flag         string    `json:"flag"`
	Created      time.Time `json:"created"`
	LastActivity time.Time `json:"last_activity"`
	// Stale says the agent was taken back after a restart of pao and has not
	// reached pao on a new link since; it is apart from Flag.
	Stale bool `json:"stale,omitempty"`
}

// KillJSON is what a kill reports.
type KillJSON struct {
	Harvest     harvest.Manifest `json:"harvest"`
	WorkdirKept bool             `json:"workdir_kept"`
	// NotCollected is an end without a harvest, as asked (ADR-0092): Harvest
	// is then empty.
	NotCollected bool `json:"not_collected,omitempty"`
}

// SpawnRequestJSON asks for an agent started from a profile.
type SpawnRequestJSON struct {
	Profile string `json:"profile"`
	Name    string `json:"name"`
	Channel string `json:"channel"`
	// Tags are the full tag set for this launch, including when seeded.
	Tags []string `json:"tags,omitempty"`
	// User is the person the agent belongs to; empty is the node's owner,
	// whom the operator acts for (ADR-0078).
	User string `json:"user,omitempty"`
	// TakeOver lets the agent take a channel that has an agent, until it ends,
	// when the channel's agent is put back; without it such a spawn is refused
	// (ADR-0079).
	TakeOver bool `json:"take_over,omitempty"`
	// Mode is the agent's own permission mode, ask, auto, skip or plan (ADR-0094);
	// empty sets none, which is ask unless a tag it carries sets one.
	Mode string `json:"mode,omitempty"`
	// Checkout is a ref its workdir checks out in place of its profile's: a
	// pull request's head (pull/<n>/head), a branch, a tag or a commit.
	Checkout string `json:"checkout,omitempty"`
	// Seed makes its workdir from a harvest, in place of the profile's source:
	// the id of any harvest the operator may read (ADR-0096), or "latest", the
	// newest of the profile's lineage. Empty starts it fresh (ADR-0089).
	Seed string `json:"seed,omitempty"`
}

// LeftJSON is an agent a restart left behind (ADR-0084): pao has no
// record of it, but its workdir is there, and its session may still run. The
// operator's kill ends it and harvests its workdir.
//
// It is also a session of any agent that a restart could not take back: one
// pao has no record of, or one it could not verify. Reason says which.
type LeftJSON struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	// Reason is "no-record" or "not-verified" for a session still running,
	// empty for a workdir whose session is gone.
	Reason string `json:"reason,omitempty"`
}

// SpawnJSON is the answer to a spawn.
type SpawnJSON struct {
	Name string `json:"name"`
}
