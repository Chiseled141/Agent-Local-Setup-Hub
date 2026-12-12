// Package ambskill embeds the same instructions distributed to agents.
package ambskill

import _ "embed"

// Markdown is the built-in amb skill.
//
//go:embed amb/SKILL.md
var Markdown string
