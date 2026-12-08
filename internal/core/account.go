package core

import (
	"context"
	"time"
)

// BudgetWindow is one of an account's limit windows: the share of it left, in
// percent, and when it resets.
type BudgetWindow struct {
	Left   float64
	Resets time.Time
}

// BudgetFigure is what a reader read of an account (ADR-0035 point 1).
type BudgetFigure struct {
	Week     BudgetWindow
	FiveHour BudgetWindow
}

// AccountReader reads one account's figure. Its error never carries a
// credential.
type AccountReader interface {
	Read(ctx context.Context) (BudgetFigure, error)
}

// TransientReadError is a read that failed for a reason that passes: the
// endpoint limited the rate, answered with a server error, or could not be
// reached. The last good figure is kept for a while, and the read tried again
// later.
type TransientReadError struct {
	Err error
	// RetryAfter is how long the endpoint asked to wait, if it said.
	RetryAfter time.Duration
}

func (e *TransientReadError) Error() string { return e.Err.Error() }
func (e *TransientReadError) Unwrap() error { return e.Err }
