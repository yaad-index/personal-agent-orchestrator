package apitypes

// UpdateStatus is local until the operator explicitly checks for a release.
type UpdateStatus struct {
	Version     string `json:"version"`
	Auto        bool   `json:"auto"`
	Pin         string `json:"pin,omitempty"`
	Unavailable string `json:"unavailable,omitempty"`
	Latest      string `json:"latest,omitempty"`
	Newer       bool   `json:"newer"`
}
