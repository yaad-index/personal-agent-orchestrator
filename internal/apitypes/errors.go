package apitypes

import "errors"

// API implementations wrap these errors so each API can map them to HTTP status codes.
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

// Wrapped carries an error under one of the sentinels above, so an API maps it
// to its status while the caller still reads the error's own words.
type Wrapped struct {
	Kind error
	Err  error
}

// Wrap carries err under kind, one of the sentinels above.
func Wrap(kind, err error) error { return Wrapped{Kind: kind, Err: err} }

func (w Wrapped) Error() string        { return w.Err.Error() }
func (w Wrapped) Is(target error) bool { return target == w.Kind }
func (w Wrapped) Unwrap() error        { return w.Err }
