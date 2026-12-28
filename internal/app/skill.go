package app

import (
	_ "embed"
	"os"
	"path/filepath"
)

// skillText is the taskdeck skill: it teaches agents the chat, task and handoff commands.
//
//go:embed skill/SKILL.md
var skillText string

// InstallSkill writes the taskdeck skill where Claude Code (~/.claude/skills) and other agents
// (~/.agents/skills) look for skills, and returns the files it wrote.
func InstallSkill(userHome string) ([]string, error) {
	var written []string
	for _, folder := range []string{filepath.Join(userHome, ".claude", "skills", "taskdeck"),
		filepath.Join(userHome, ".agents", "skills", "taskdeck")} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return written, err
		}
		path := filepath.Join(folder, "SKILL.md")
		if err := writeFileAtomically(path, skillText); err != nil {
			return written, err
		}
		written = append(written, path)
	}
	return written, nil
}
