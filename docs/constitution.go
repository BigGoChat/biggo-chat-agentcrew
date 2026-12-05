// Package docs carries the documents that are compiled into the binary.
package docs

import _ "embed"

// Constitution is the Agentcrew Constitution: the standing rules every
// session is given. The Markdown file is the single source. It is what the
// owner reads and amends, and it is what the agents are shown.
//
//go:embed agentcrew-constitution.md
var Constitution string
