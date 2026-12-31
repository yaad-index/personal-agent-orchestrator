package apitypes

import (
	"errors"
	"time"
)

// NoticeJSON is a condition the operator must know of, shown as a banner
// until the operator dismisses it: what failed and why, and since when.
type NoticeJSON struct {
	Key   string    `json:"key"`
	Text  string    `json:"text"`
	Since time.Time `json:"since"`
	// Rev is the notice's revision, which a dismissal names.
	Rev uint64 `json:"rev"`
}

// DismissJSON names the notice to dismiss, as it read when it was shown.
type DismissJSON struct {
	Key string `json:"key"`
	Rev uint64 `json:"rev"`
}

// ErrNoticeChanged is a dismissal of a notice that has changed since it was
// shown, so what it says now was not seen; it is answered 409.
var ErrNoticeChanged = errors.New("the notice has changed since it was shown")
