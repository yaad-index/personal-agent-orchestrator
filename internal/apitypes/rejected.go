package apitypes

import "time"

// RejectedJSON is one entry of the record of inbounds pao did not act on
// (ADR-0019 point 7). The payload is stranger content: it is for the operator to
// read, and goes nowhere else.
type RejectedJSON struct {
	Channel string    `json:"channel"`
	Sender  string    `json:"sender"`
	Name    string    `json:"name,omitempty"`
	Kind    string    `json:"kind"`
	Reason  string    `json:"reason"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Count   int       `json:"count"`
	Payload string    `json:"payload"`
}
