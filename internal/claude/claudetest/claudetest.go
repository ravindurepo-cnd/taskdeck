// Package claudetest writes Claude Code transcripts shaped like real ones, for tests.
package claudetest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude"
)

// Entry is one transcript line.
type Entry map[string]any

// UserPrompt is a prompt the user typed.
func UserPrompt(text string, moment time.Time) Entry {
	return entry("user", moment, map[string]any{"role": "user", "content": text})
}

// ToolResult is the user-side entry that carries a tool's output.
func ToolResult(moment time.Time) Entry {
	return entry("user", moment, map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": "ok"},
	}})
}

// MetaUser is an injected user entry (skill text, reminders) that the user did not type.
func MetaUser(text string, moment time.Time) Entry {
	line := UserPrompt(text, moment)
	line["isMeta"] = true
	return line
}

// AgentText is an assistant text block; stopReason is "end_turn" when the turn is over.
func AgentText(text string, moment time.Time, stopReason string) Entry {
	return entry("assistant", moment, map[string]any{
		"role":        "assistant",
		"content":     []any{map[string]any{"type": "text", "text": text}},
		"stop_reason": stopReason,
	})
}

// AgentToolUse is an assistant tool call.
func AgentToolUse(moment time.Time) Entry {
	return entry("assistant", moment, map[string]any{
		"role": "assistant",
		"content": []any{map[string]any{
			"type": "tool_use", "id": "toolu_1", "name": "Bash", "input": map[string]any{},
		}},
		"stop_reason": "tool_use",
	})
}

func entry(kind string, moment time.Time, message map[string]any) Entry {
	return Entry{
		"type":        kind,
		"isSidechain": false,
		"timestamp":   moment.UTC().Format(time.RFC3339Nano),
		"message":     message,
	}
}

// Write stores entries as <root>/<encoded workDir>/<sessionID>.jsonl, with the bookkeeping
// lines Claude Code puts first, and returns the path.
func Write(t *testing.T, root, workDir, sessionID string, entries ...Entry) string {
	t.Helper()
	folder := claude.ProjectDir(root, workDir)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := []string{`{"type":"mode","mode":"normal","sessionId":"` + sessionID + `"}`}
	for _, line := range entries {
		line["sessionId"] = sessionID
		line["cwd"] = workDir
		encoded, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(encoded))
	}
	path := filepath.Join(folder, sessionID+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
