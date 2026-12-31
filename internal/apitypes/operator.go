package apitypes

type TargetJSON struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type PostMessageRequest struct {
	Sender     string     `json:"sender"`
	Text       string     `json:"text"`
	Target     TargetJSON `json:"target"`
	Reply      string     `json:"reply"`
	ReplyQuote string     `json:"reply_quote"`
}

type ResultJSON struct {
	Agent    string `json:"agent"`
	Launched bool   `json:"launched"`
	Error    string `json:"error,omitempty"`
}

type DeliveryJSON struct {
	ID      string       `json:"id,omitempty"`
	Results []ResultJSON `json:"results"`
	// Reply is the answer to a /pao command that routed nothing, for the sender.
	Reply string `json:"reply,omitempty"`
}

type DecisionRequest struct {
	ID       string `json:"id"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	// Scope is what an "always" remembers of a command: empty for exactly
	// it, "any" for it with any arguments (ADR-0091).
	Scope string `json:"scope"`
}

type OperatorRequest struct {
	Operator bool `json:"operator"`
}

type PermissionRequest struct {
	Channel string `json:"channel"`
}

type InviteRequest struct {
	Subject    string `json:"subject"`
	TTLSeconds int    `json:"ttl_seconds,omitempty"`
}
