// Package docs holds the documentation pages as files in the binary, so the
// node can serve the docs of the version that is running (see internal/docsite).
package docs

import "embed"

// Pages are the Markdown pages of this folder and of design/.
//
//go:embed *.md design/*.md
var Pages embed.FS
