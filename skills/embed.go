package skills

import "embed"

// FS embeds the Fenfa Agent Skill files (SKILL.md and references) into the binary.
//
//go:embed fenfa/SKILL.md fenfa/references/*.md
var FS embed.FS
