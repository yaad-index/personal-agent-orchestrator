package apitypes

import "time"

// ChannelConfigJSON is a channel's definition as the configuration holds it.
// Its credential is named, by a variable or a secret, never given: no request
// or answer here carries a credential's value (ADR-0057 point 1).
type ChannelConfigJSON struct {
	// Internal claim scope, never supplied by an API client.
	AddedBy    string            `json:"-"`
	UpdateOnly bool              `json:"-"`
	ID         int               `json:"id"`
	Name       string            `json:"name"`
	Provider   string            `json:"provider"`
	Owner      string            `json:"owner"`
	Target     string            `json:"target"`
	Groups     []GroupConfigJSON `json:"groups,omitempty"`
}

// ClaimTokenJSON answers a request for a claim token (ADR-0083): the owner
// posts "/claim <Token>" in the conversation, until Expires, and the channel
// is then defined.
type ClaimTokenJSON struct {
	Token   string    `json:"token"`
	Expires time.Time `json:"expires"`
}

// ProviderJSON is a provider as the UI shows it (ADR-0058 point 1): defined in
// the configuration only, so the UI lists it and changes nothing of it. Its
// credential is shown only as resolving or not (ADR-0057 point 4).
type ProviderJSON struct {
	Name       string               `json:"name"`
	Kind       string               `json:"kind"`
	Credential CredentialStatusJSON `json:"credential"`
	// Channels are the channels it carries, by name, none if it carries none.
	Channels []string `json:"channels,omitempty"`
}

// GroupConfigJSON is a group a channel serves, as the configuration holds it.
type GroupConfigJSON struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Members string            `json:"members"`
	Topics  []TopicConfigJSON `json:"topics,omitempty"`
}

// TopicConfigJSON is a named topic of a group.
type TopicConfigJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CredentialStatusJSON says whether a channel's credential reference resolves,
// and if not, why, naming where it looked; never what it found (ADR-0057
// point 4).
type CredentialStatusJSON struct {
	Resolves bool   `json:"resolves"`
	Problem  string `json:"problem,omitempty"`
}

// ChannelConfigEntryJSON is one channel of the configuration on disk.
type ChannelConfigEntryJSON struct {
	ChannelConfigJSON
	// Managed is true for a channel in the file pao manages, which the UI may
	// change, and false for one in pao.yaml, which it shows only (ADR-0055).
	Managed bool `json:"managed"`
	// Applied is true when the running node uses this definition as it is;
	// false until pao next starts.
	Applied bool `json:"applied"`
}

// ChannelConfigListJSON is the configuration's channels and what a form needs
// to define one.
type ChannelConfigListJSON struct {
	Owner string `json:"owner"`
	// ManagedFile is the file pao manages, or empty when the configuration
	// names none, in which case nothing here can be changed.
	ManagedFile string                   `json:"managed_file"`
	Channels    []ChannelConfigEntryJSON `json:"channels"`
	// RestartNeeded is true when what is on disk differs from what runs.
	RestartNeeded bool `json:"restart_needed"`
	// Providers are the providers the configuration defines, which a channel
	// is put on.
	Providers []ProviderJSON `json:"providers"`
}
