package apitypes

// GrantJSON is one grant of the access matrix: a subject ("operator" or
// "agent:<name>") given one resource by name, or every resource of the kind that
// carries a tag (ADR-0012 points 3 and 5).
type GrantJSON struct {
	Subject string `json:"subject"`
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Tag     string `json:"tag,omitempty"`
}

// GrantsJSON is the grants, and the version of the stored document they come from.
type GrantsJSON struct {
	Version uint64      `json:"version"`
	Grants  []GrantJSON `json:"grants"`
}

// GrantChangeJSON says whether a grant or a revocation changed anything.
type GrantChangeJSON struct {
	Changed bool `json:"changed"`
}
