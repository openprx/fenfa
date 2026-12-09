package skills

import "embed"

// FS embeds the Fenfa Agent Skill (SKILL.md) into the binary.
//
//go:embed fenfa/SKILL.md
var FS embed.FS
