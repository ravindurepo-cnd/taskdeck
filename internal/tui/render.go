package tui

import (
	"fmt"
	"strings"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
)

const (
	kindColumnWidth   = 9
	titleColumnWidth  = 30
	actionColumnWidth = 24
)

// FormatRow renders one task line: kind tag, title, next action (or status line when there is
// no next action), the reason in brackets, and any doctor note.
func FormatRow(ranked store.RankedTask, note string) string {
	task := ranked.Task
	action := task.NextAction
	if action == "" {
		action = task.StatusLine
	}
	row := fmt.Sprintf("%s%s%s(%s)",
		padRight("["+task.Kind+"]", kindColumnWidth),
		padRight(truncate(task.Title, titleColumnWidth-2), titleColumnWidth),
		padRight(truncate(action, actionColumnWidth-2), actionColumnWidth),
		ranked.Reason)
	if note != "" {
		row += "  ! " + note
	}
	return row
}

// FormatBrokenLines renders the BROKEN section's lines, problems first.
func FormatBrokenLines(board app.Board) []string {
	var lines []string
	for _, problem := range board.Problems {
		lines = append(lines, "! "+problem)
	}
	for _, broken := range board.Broken {
		lines = append(lines, fmt.Sprintf("! %s: %s", broken.ID, broken.Reason))
	}
	return lines
}

// FormatPlainList renders the board as `taskdeck list` prints it: rows end with the task id
// so scripts can pick it up.
func FormatPlainList(board app.Board) string {
	var builder strings.Builder
	for _, section := range board.Sections {
		if len(section.Tasks) == 0 {
			continue
		}
		builder.WriteString(section.Group.Title() + "\n")
		for _, ranked := range section.Tasks {
			builder.WriteString("  " + FormatRow(ranked, board.Notes[ranked.Task.ID]) +
				"  " + ranked.Task.ID + "\n")
		}
	}
	if brokenLines := FormatBrokenLines(board); len(brokenLines) > 0 {
		builder.WriteString("BROKEN\n")
		for _, line := range brokenLines {
			builder.WriteString("  " + line + "\n")
		}
	}
	if builder.Len() == 0 {
		return "no open tasks\n"
	}
	return builder.String()
}

func truncate(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit <= 1 {
		return string(runes[:limit])
	}
	return string(runes[:limit-1]) + "…"
}

func padRight(text string, width int) string {
	padding := width - len([]rune(text))
	if padding < 1 {
		padding = 1
	}
	return text + strings.Repeat(" ", padding)
}
