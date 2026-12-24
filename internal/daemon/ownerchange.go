package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// ownerChangesFile is the stored list of the channels whose owner a claim
// changed and whose former owner's bindings, streams and defaults are not yet
// all cleared, in the state directory.
const ownerChangesFile = "owner-changes.json"

// ownerChange is a channel as it was before a claim gave it owner.
type ownerChange struct {
	Was   config.Channel `json:"was"`
	Owner string         `json:"owner"`
}

// ownerChanges keeps the owner changes whose clearing is not done, so that one
// a claim could not finish is finished when pao next starts, which is when the
// new owner takes the channel (ADR-0128 point 3).
type ownerChanges struct {
	path string
	mu   sync.Mutex
}

func (c *ownerChanges) read() ([]ownerChange, error) {
	b, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("owner changes: %w", err)
	}
	var out []ownerChange
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("owner changes: %s: %w", c.path, err)
	}
	return out, nil
}

// begin records that the channel was is to be given owner, before the change
// is written. A change recorded for the channel before is kept as it was, so
// the clearing also covers the owner before that one.
func (c *ownerChanges) begin(was config.Channel, owner string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	list, err := c.read()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(list, func(x ownerChange) bool { return x.Was.Name == was.Name }); i >= 0 {
		list[i].Owner = owner
	} else {
		list = append(list, ownerChange{Was: was, Owner: owner})
	}
	return statefile.Write(c.path, list)
}

// done forgets the change of the named channel's owner.
func (c *ownerChanges) done(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	list, err := c.read()
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(slices.Clone(list), func(x ownerChange) bool { return x.Was.Name == name })
	if len(next) == len(list) {
		return nil
	}
	return statefile.Write(c.path, next)
}

// finish clears, as pao starts, what the former owner bound to each channel
// whose change of owner was recorded and not done. A change whose channel the
// node does not run with its new owner was never written, and is forgotten.
// One whose clearing fails again is kept for the next start.
func (c *ownerChanges) finish(running []config.Channel, clear func(was config.Channel, owner string) error) {
	list, err := c.read()
	if err != nil {
		slog.Warn("the unfinished changes of channel owners could not be read", "error", err)
		return
	}
	for _, oc := range list {
		i := slices.IndexFunc(running, func(x config.Channel) bool { return x.Name == oc.Was.Name })
		if i >= 0 && running[i].Owner == oc.Owner {
			if err := clear(oc.Was, oc.Owner); err != nil {
				slog.Warn("what a channel's former owner bound to it could not all be cleared; it is tried again at the next start", "channel", oc.Was.Name, "owner", oc.Owner, "error", err)
				continue
			}
			slog.Info("cleared what a channel's former owner bound to it", "channel", oc.Was.Name, "former", oc.Was.Owner, "owner", oc.Owner)
		}
		if err := c.done(oc.Was.Name); err != nil {
			slog.Warn("a finished change of a channel's owner could not be forgotten", "channel", oc.Was.Name, "error", err)
		}
	}
}
