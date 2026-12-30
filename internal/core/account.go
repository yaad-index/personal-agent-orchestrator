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

// BudgetReport is what an agent's backend gave it of its account's budget
// (ADR-0110): the figure, if the backend gave one, and whether the agent has
// made a model call yet. A backend gives the figure only after a call.
type BudgetReport struct {
	Figure *BudgetFigure
	Called bool
}

// BudgetAdmission is a single dispatch decision and the reason to record
// when it proceeds without a current figure (ADR-0110).
type BudgetAdmission struct {
	Allowed   bool
	Bootstrap bool
	Rule      string
	// Release returns a reserved bootstrap if dispatch fails before delivery.
	Release func()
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
