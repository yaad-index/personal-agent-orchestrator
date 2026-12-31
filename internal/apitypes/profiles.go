package apitypes

// TemplateJSON is a template in the profiles directory, named by its file
// (ADR-0065 point 5). Templates are read here, not written.
type TemplateJSON struct {
	Name        string `json:"name"`
	Model       string `json:"model,omitempty"`
	Description string `json:"description,omitempty"`
	Backend     string `json:"backend,omitempty"`
	// Account is the account the template's agents draw on.
	Account string `json:"account,omitempty"`
	// Error is why the file is no template the node would load.
	Error string `json:"error,omitempty"`
}

// TemplateFileJSON is a template with its file's text.
type TemplateFileJSON struct {
	TemplateJSON
	Text string `json:"text"`
}
