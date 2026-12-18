package budget

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Override is the operator's stand-in for an account's unreadable figure
// (ADR-0108): while it holds, the account at fault has headroom. A readable
// figure always gates, override or not.
type Override struct {
	SetAt time.Time `json:"set_at"`
	Until time.Time `json:"until"`
}

// ErrNoOverride is clearing an account that has no override.
var ErrNoOverride = errors.New("the account has no budget override")

// WithOverrides keeps the operator's overrides in path, so a restart neither
// drops one nor resets its clock (ADR-0108 point 2). Without it they last only
// as long as the process.
func WithOverrides(path string) Option { return func(b *Book) { b.overrideFile = path } }

// metered reports whether account is one the config defines as metered: the
// only kind an override is for. The caller holds b.mu.
func (b *Book) metered(account string) bool {
	s, ok := b.statuses[account]
	return ok && s.State != Unmetered
}

// SetOverride places an override on a configured, metered account until the
// given time, replacing one it has. It is the operator's alone: only the
// operator surface calls it (ADR-0108 point 3).
func (b *Book) SetOverride(account string, until time.Time) (Override, error) {
	b.endOverrides()
	b.mu.Lock()
	if !b.metered(account) {
		_, configured := b.statuses[account]
		b.mu.Unlock()
		if configured {
			return Override{}, fmt.Errorf("account %q is unmetered: it never lacks headroom", account)
		}
		return Override{}, fmt.Errorf("account %q is not configured", account)
	}
	at := b.now()
	if !until.After(at) {
		b.mu.Unlock()
		return Override{}, fmt.Errorf("the override must end after now, not at %s", until.Format(time.RFC3339))
	}
	o := Override{SetAt: at, Until: until}
	prev, had := b.overrides[account]
	b.overrides[account] = o
	err := b.saveOverrides()
	if err != nil {
		if had {
			b.overrides[account] = prev
		} else {
			delete(b.overrides, account)
		}
	}
	state := b.aged(b.statuses[account]).State
	b.mu.Unlock()
	if err != nil {
		return Override{}, fmt.Errorf("the override could not be kept: %w", err)
	}
	slog.Warn("budget: the operator set a budget override", "account", account, "until", until, "state", state)
	return o, nil
}

// ClearOverride ends an account's override now.
func (b *Book) ClearOverride(account string) error {
	b.endOverrides()
	b.mu.Lock()
	o, ok := b.overrides[account]
	if !ok {
		b.mu.Unlock()
		return ErrNoOverride
	}
	delete(b.overrides, account)
	if err := b.saveOverrides(); err != nil {
		b.overrides[account] = o
		b.mu.Unlock()
		return fmt.Errorf("the override could not be cleared: %w", err)
	}
	b.mu.Unlock()
	slog.Warn("budget: budget override ended: the operator cleared it", "account", account, "until", o.Until)
	return nil
}

// Overriding reports whether work for account has headroom only through the
// operator's override, and until when: the account is at fault and an override
// holds. Each
// dispatch it says so of is logged as one that ran without a real budget read
// (ADR-0108 point 6).
func (b *Book) Overriding(account string) (until time.Time, ok bool) {
	b.endOverrides()
	s := b.Status(account)
	if s.State != Fault || s.Override == nil {
		return time.Time{}, false
	}
	return s.Override.Until, true
}

// endOverrides ends every override past its time, and says so.
func (b *Book) endOverrides() {
	b.mu.Lock()
	at := b.now()
	var ended []string
	for n, o := range b.overrides {
		if !at.Before(o.Until) {
			ended = append(ended, n)
		}
	}
	if len(ended) == 0 {
		b.mu.Unlock()
		return
	}
	sort.Strings(ended)
	until := map[string]time.Time{}
	for _, n := range ended {
		until[n] = b.overrides[n].Until
		delete(b.overrides, n)
	}
	err := b.saveOverrides()
	b.mu.Unlock()
	if err != nil {
		// Each one ended all the same: one read back after a restart is past its
		// time and ends again.
		slog.Warn("budget: the ended budget overrides could not be removed from the state file", "error", err)
	}
	for _, n := range ended {
		slog.Warn("budget: budget override ended: its time ran out", "account", n, "until", until[n])
	}
}

// loadOverrides reads the kept overrides. One past its time, or for an account
// the config no longer defines as metered, ends. A file that cannot be read
// leaves none: an unreadable figure then blocks, as it does by default.
func (b *Book) loadOverrides() {
	if b.overrideFile == "" {
		return
	}
	raw, err := os.ReadFile(b.overrideFile)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var kept map[string]Override
	if err == nil {
		err = json.Unmarshal(raw, &kept)
	}
	if err != nil {
		slog.Error("budget: the budget overrides could not be read; none holds", "file", b.overrideFile, "error", err)
		return
	}
	at := b.now()
	names := make([]string, 0, len(kept))
	for n := range kept {
		names = append(names, n)
	}
	sort.Strings(names)
	dropped := false
	for _, n := range names {
		o := kept[n]
		switch {
		case !b.metered(n):
			dropped = true
			slog.Warn("budget: budget override ended: the account is no longer a configured metered one", "account", n, "until", o.Until)
		case !at.Before(o.Until):
			dropped = true
			slog.Warn("budget: budget override ended: its time ran out", "account", n, "until", o.Until)
		default:
			b.overrides[n] = o
			slog.Warn("budget: a budget override holds", "account", n, "until", o.Until)
		}
	}
	if dropped {
		if err := b.saveOverrides(); err != nil {
			slog.Warn("budget: the ended budget overrides could not be removed from the state file", "error", err)
		}
	}
}

// saveOverrides writes the overrides to their file, whole or not at all. The
// caller holds b.mu.
func (b *Book) saveOverrides() error {
	if b.overrideFile == "" {
		return nil
	}
	raw, err := json.Marshal(b.overrides)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(b.overrideFile), ".budget-overrides-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), b.overrideFile)
}
