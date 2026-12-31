package apitypes

// BackendJSON is one backend in use on the node: the templates that run it,
// the agents running on it and the launchProfiles that spawn onto it.
type BackendJSON struct {
	Name           string                `json:"name"`
	Templates      []BackendTemplateJSON `json:"templates"`
	Agents         []BackendAgentJSON    `json:"agents"`
	LaunchProfiles []string              `json:"launchProfiles"`
}

// BackendTemplateJSON is a template of a backend, with its default account.
type BackendTemplateJSON struct {
	Name    string `json:"name"`
	Account string `json:"account,omitempty"`
}

// BackendAgentJSON lists an agent with its account and the profile it was
// started from.
type BackendAgentJSON struct {
	Name    string `json:"name"`
	Account string `json:"account,omitempty"`
	Profile string `json:"profile,omitempty"`
	State   string `json:"state"`
}
