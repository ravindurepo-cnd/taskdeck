package claude_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/claude/claudetest"
)

var start = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

func minutes(count int) time.Time { return start.Add(time.Duration(count) * time.Minute) }

// TestProjectDirEncoding uses paths whose project folders were matched by hand on the
// user's Mac (see docs/claude-code-paths.md), plus edge cases.
func TestProjectDirEncoding(t *testing.T) {
	cases := map[string]string{
		"/Users/user/Documents/CutDry/cut-and-dry":                                     "-Users-user-Documents-CutDry-cut-and-dry",
		"/Users/user/Documents/CutDry/cut-and-dry/.claude/worktrees/psup-2380-writers": "-Users-user-Documents-CutDry-cut-and-dry--claude-worktrees-psup-2380-writers",
		"/Users/user/orca/workspaces/cut-and-dry/S-W-route-522":                        "-Users-user-orca-workspaces-cut-and-dry-S-W-route-522",
		"/Users/me/code/cut-and-dry":                                                   "-Users-me-code-cut-and-dry",
		"/Users/me/code/cut-and-dry/.claude/worktrees/x":                               "-Users-me-code-cut-and-dry--claude-worktrees-x",
		"/private/tmp/scratch_pad/E&S will call":                                       "-private-tmp-scratch-pad-E-S-will-call",
	}
	for workDir, expected := range cases {
		if actual := filepath.Base(claude.ProjectDir("/root", workDir)); actual != expected {
			t.Errorf("ProjectDir(%q) = %q; want %q", workDir, actual, expected)
		}
	}
}

func TestReadSummarisesTranscript(t *testing.T) {
	root := t.TempDir()
	path := claudetest.Write(t, root, "/work/repo-fix", "session-1",
		claudetest.MetaUser("skill text", minutes(0)),
		claudetest.UserPrompt("<command-name>/model</command-name>", minutes(0)),
		claudetest.UserPrompt("Look at the retry logic", minutes(1)),
		claudetest.AgentToolUse(minutes(2)),
		claudetest.ToolResult(minutes(3)),
		claudetest.AgentText("Found it.\n\nShould I keep the 3 retries?", minutes(4), "end_turn"),
	)
	summary, err := claude.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Messages != 4 {
		t.Errorf("Messages = %d; want 4", summary.Messages)
	}
	if summary.LastUserText != "Look at the retry logic" || len(summary.PromptTimes) != 1 {
		t.Errorf("LastUserText = %q, prompts = %v", summary.LastUserText, summary.PromptTimes)
	}
	if summary.LastAgentText != "Found it.\n\nShould I keep the 3 retries?" ||
		!summary.LastAgentAt.Equal(minutes(4)) || !summary.LastActivity.Equal(minutes(4)) {
		t.Errorf("summary = %+v", summary)
	}
	if !summary.WaitingOnUser {
		t.Error("an ended turn should be waiting on the user")
	}
	if summary.PromptsSince(minutes(0)) != 1 || summary.PromptsSince(minutes(1)) != 0 {
		t.Error("PromptsSince miscounted")
	}
}

func TestReadAgentStillWorking(t *testing.T) {
	root := t.TempDir()
	path := claudetest.Write(t, root, "/work/repo", "session-2",
		claudetest.UserPrompt("Fix it", minutes(1)),
		claudetest.AgentText("On it.", minutes(2), "tool_use"),
		claudetest.AgentToolUse(minutes(2)),
		claudetest.ToolResult(minutes(3)),
	)
	summary, err := claude.Read(path)
	if err != nil || summary.WaitingOnUser {
		t.Errorf("WaitingOnUser = %v, err = %v; want false", summary.WaitingOnUser, err)
	}
}

func TestReadInterruptedTurnWaitsOnUser(t *testing.T) {
	root := t.TempDir()
	path := claudetest.Write(t, root, "/work/repo", "session-3",
		claudetest.UserPrompt("Fix it", minutes(1)),
		claudetest.AgentToolUse(minutes(2)),
		claudetest.UserPrompt("[Request interrupted by user]", minutes(3)),
	)
	summary, _ := claude.Read(path)
	if !summary.WaitingOnUser || summary.LastUserText != "Fix it" {
		t.Errorf("summary = %+v", summary)
	}
}

func TestTranscriptPathFallsBackToAnyProject(t *testing.T) {
	root := t.TempDir()
	expected := claudetest.Write(t, root, "/somewhere/else", "session-4",
		claudetest.UserPrompt("hi", minutes(1)))
	if path, ok := claude.TranscriptPath(root, "/work/repo", "session-4"); !ok || path != expected {
		t.Errorf("TranscriptPath = %q, %v", path, ok)
	}
	if _, ok := claude.TranscriptPath(root, "/work/repo", "missing"); ok {
		t.Error("missing session found")
	}
	if _, ok := claude.TranscriptPath(root, "/work/repo", "*"); ok {
		t.Error("glob characters accepted as a session id")
	}
}

func TestTailKeepsLastProseMessages(t *testing.T) {
	root := t.TempDir()
	path := claudetest.Write(t, root, "/work/repo", "session-5",
		claudetest.UserPrompt("first", minutes(1)),
		claudetest.AgentText("second\nline", minutes(2), "end_turn"),
		claudetest.AgentToolUse(minutes(3)),
		claudetest.UserPrompt("third", minutes(4)),
	)
	lines, err := claude.Tail(path, 2)
	if err != nil || len(lines) != 2 || lines[0] != "assistant: second line" || lines[1] != "user: third" {
		t.Errorf("Tail = %q, %v", lines, err)
	}
}

func TestSessionsRecordingDir(t *testing.T) {
	root := t.TempDir()
	older := claudetest.Write(t, root, "/work/repo-a", "older",
		claudetest.UserPrompt("one", minutes(1)))
	newer := claudetest.Write(t, root, "/work/repo-a", "newer",
		claudetest.UserPrompt("two", minutes(2)))
	claudetest.Write(t, root, "/work/repo/a", "collides",
		claudetest.UserPrompt("other dir, same encoded folder", minutes(3)))
	folder := filepath.Dir(older)
	_ = os.WriteFile(filepath.Join(folder, "older.orphaned-1-abc.jsonl"), []byte("{}\n"), 0o600)
	_ = os.WriteFile(filepath.Join(folder, "empty.jsonl"), []byte(`{"type":"mode"}`+"\n"), 0o600)
	moved := `{"type":"user","cwd":"/work","message":{"content":"start elsewhere"}}` + "\n" +
		`{"type":"user","cwd":"/work/repo-a","message":{"content":"moved in"}}` + "\n"
	_ = os.WriteFile(filepath.Join(folder, "moved.jsonl"), []byte(moved), 0o600)
	_ = os.Chtimes(filepath.Join(folder, "moved.jsonl"), minutes(0), minutes(0))
	_ = os.Chtimes(older, minutes(1), minutes(1))
	_ = os.Chtimes(newer, minutes(2), minutes(2))
	sessions := claude.SessionsRecordingDir(root, "/work/repo-a", nil)
	var ids []string
	for _, session := range sessions {
		ids = append(ids, session.SessionID)
	}
	if strings.Join(ids, ",") != "newer,older,moved" {
		t.Errorf("sessions = %v", ids)
	}
	if skipped := claude.SessionsRecordingDir(root, "/work/repo-a", map[string]bool{"newer": true}); len(skipped) != 2 {
		t.Errorf("skip list ignored: %+v", skipped)
	}
}

func TestReaderOnlyParsesAppendedLines(t *testing.T) {
	root := t.TempDir()
	path := claudetest.Write(t, root, "/work", "growing",
		claudetest.UserPrompt("go", minutes(1)),
		claudetest.AgentText("working", minutes(2), "tool_use"))
	reader := claude.NewReader(path)
	first, _ := reader.Update()
	if first.Messages != 2 || first.WaitingOnUser {
		t.Fatalf("first = %+v", first)
	}
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = file.WriteString(`{"type":"assistant","timestamp":"2026-12-04T09:03:00Z","message":{"content":[{"type":"text","text":"Done. Ship it?"}],"stop_reason":"end_turn"}}` + "\n")
	_, _ = file.WriteString(`{"type":"user","timestamp":"2026-12-04T09:04:00Z","message":{"content":"half a li`)
	_ = file.Close()
	second, _ := reader.Update()
	if second.Messages != 3 || !second.WaitingOnUser || second.LastAgentText != "Done. Ship it?" {
		t.Errorf("second = %+v", second)
	}
	whole, _ := claude.Read(path)
	if whole.Messages != second.Messages || whole.LastAgentText != second.LastAgentText {
		t.Errorf("incremental %+v differs from whole %+v", second, whole)
	}
}

func TestSessionFirstActivity(t *testing.T) {
	root := t.TempDir()
	path := claudetest.Write(t, root, "/work", "first", claudetest.UserPrompt("hi", minutes(1)),
		claudetest.AgentText("hello", minutes(2), "end_turn"))
	summary, _ := claude.Read(path)
	if !summary.FirstActivity.Equal(minutes(1)) || !summary.LastActivity.Equal(minutes(2)) {
		t.Errorf("summary = %+v", summary)
	}
}
