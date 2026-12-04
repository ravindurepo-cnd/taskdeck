package claude_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/claude/claudetest"
)

var start = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

func minutes(count int) time.Time { return start.Add(time.Duration(count) * time.Minute) }

func TestProjectDirEncoding(t *testing.T) {
	cases := map[string]string{
		"/Users/me/code/cut-and-dry":                     "-Users-me-code-cut-and-dry",
		"/Users/me/code/cut-and-dry/.claude/worktrees/x": "-Users-me-code-cut-and-dry--claude-worktrees-x",
		"/private/tmp/scratch_pad/E&S will call":         "-private-tmp-scratch-pad-E-S-will-call",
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
	if workDir := claude.WorkDirOf(path); workDir != "/work/repo" {
		t.Errorf("WorkDirOf = %q", workDir)
	}
}

func TestSessionsStartedIn(t *testing.T) {
	root := t.TempDir()
	older := claudetest.Write(t, root, "/work/repo-a", "older",
		claudetest.UserPrompt("one", minutes(1)))
	newer := claudetest.Write(t, root, "/work/repo-a", "newer",
		claudetest.UserPrompt("two", minutes(2)))
	claudetest.Write(t, root, "/work/repo/a", "collides",
		claudetest.UserPrompt("other dir, same encoded folder", minutes(3)))
	orphaned := filepath.Join(filepath.Dir(older), "older.orphaned-1-abc.jsonl")
	if err := os.WriteFile(orphaned, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(older, minutes(1), minutes(1)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newer, minutes(2), minutes(2)); err != nil {
		t.Fatal(err)
	}
	sessions := claude.SessionsStartedIn(root, "/work/repo-a")
	if len(sessions) != 2 || sessions[0].SessionID != "newer" || sessions[1].SessionID != "older" {
		t.Errorf("sessions = %+v", sessions)
	}
}
