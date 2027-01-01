package apitypes

// TargetJSON identifies the destination of an operator message.
type TargetJSON struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// PostMessageRequest is the body of POST /v1/messages.
type PostMessageRequest struct {
	Sender     string     `json:"sender"`
	Text       string     `json:"text"`
	Target     TargetJSON `json:"target"`
	Reply      string     `json:"reply"`
	ReplyQuote string     `json:"reply_quote"`
}

// ResultJSON reports delivery to one agent.
type ResultJSON struct {
	Agent    string `json:"agent"`
	Launched bool   `json:"launched"`
	Error    string `json:"error,omitempty"`
}

// DeliveryJSON reports the outcome of an operator message.
type DeliveryJSON struct {
	ID      string       `json:"id,omitempty"`
	Results []ResultJSON `json:"results"`
	// Reply is the answer to a /pao command that routed nothing, for the sender.
	Reply string `json:"reply,omitempty"`
}

// DecisionRequest records an operator decision on a pending request.
type DecisionRequest struct {
	ID       string `json:"id"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	// Scope is what an "always" remembers of a command: empty for exactly
	// it, "any" for it with any arguments (ADR-0091).
	Scope string `json:"scope"`
}

// OperatorRequest sets a subject’s operator status.
type OperatorRequest struct {
	Operator bool `json:"operator"`
}

// PermissionRequest selects a permission channel for a subject.
type PermissionRequest struct {
	Channel string `json:"channel"`
}

// InviteRequest requests an invitation for a subject.
type InviteRequest struct {
	Subject    string `json:"subject"`
	TTLSeconds int    `json:"ttl_seconds,omitempty"`
}
