package app

import (
	"os"
	"path/filepath"
	"strings"

	"taskdeck/internal/store"
)

// FirstPrompt is what a new chat is told first: which task and chat it is, the brief to read,
// and where the project's shared language lives, so it starts from the essentials and not from
// a copy of another chat's conversation.
func FirstPrompt(task store.Task, chat store.Chat, briefPath string, glossaryPaths []string) string {
	ticket := ""
	if task.Ticket != "" {
		ticket = " (ticket " + task.Ticket + ")"
	}
	lines := []string{
		`You are working on taskdeck task "` + task.Title + `"` + ticket + ` as the chat "` + chat.Name + `".`,
		"Start by reading the brief: " + briefPath,
	}
	if len(glossaryPaths) > 0 {
		lines = append(lines, "Shared language: "+strings.Join(glossaryPaths, ", "))
	}
	lines = append(lines, "Then reply with your plan in two lines and wait for my go-ahead.")
	return strings.Join(lines, "\n")
}

// GlossaryPaths lists the glossary map, glossary and decision records (as the domain-modeling
// skill writes them) that exist under directory, in that order.
func GlossaryPaths(directory string) []string {
	var paths []string
	for _, name := range []string{"GLOSSARY-MAP.md", "GLOSSARY.md", filepath.Join("docs", "adr")} {
		path := filepath.Join(directory, name)
		if _, err := os.Stat(path); err == nil {
			paths = append(paths, path)
		}
	}
	return paths
}
