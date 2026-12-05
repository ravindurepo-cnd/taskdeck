package claude_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskdeck/internal/claude"
	"taskdeck/internal/claude/claudetest"
)

func TestChatIndexFindsChatsThatWorkedInADirWhereverStored(t *testing.T) {
	root := t.TempDir()
	movedIn := claudetest.Write(t, root, "/code", "moved-in",
		claudetest.UserPrompt("start in the parent", minutes(1)))
	appendLine(t, movedIn, `{"type":"user","cwd":"/code/project-feature","message":{"content":"now in the worktree"}}`)
	appendLine(t, movedIn, `{"type":"ai-title","aiTitle":"samsara integration data fetch"}`)
	claudetest.Write(t, root, "/code/project-feature", "started-there",
		claudetest.UserPrompt("hi", minutes(2)))
	claudetest.Write(t, root, "/code/project-other", "unrelated", claudetest.UserPrompt("x", minutes(3)))
	index := claude.NewChatIndex(root)
	if err := index.Refresh(); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, chat := range index.ChatsRecording("/code/project-feature") {
		ids = append(ids, chat.SessionID)
	}
	if len(ids) != 2 || !contains(ids, "moved-in") || !contains(ids, "started-there") {
		t.Errorf("chats = %v", ids)
	}
	moved, _ := index.Get("moved-in")
	if moved.Title != "samsara integration data fetch" || moved.FirstDir != "/code" || moved.ResumeDir != "/code" {
		t.Errorf("moved = %+v", moved)
	}
}

func TestChatIndexOnlyReadsAppendedLines(t *testing.T) {
	root := t.TempDir()
	path := claudetest.Write(t, root, "/code", "growing", claudetest.UserPrompt("hi", minutes(1)))
	index := claude.NewChatIndex(root)
	_ = index.Refresh()
	if chats := index.ChatsRecording("/code/project-late"); len(chats) != 0 {
		t.Fatalf("found too early: %+v", chats)
	}
	appendLine(t, path, `{"type":"user","cwd":"/code/project-late","message":{"content":"moved"}}`)
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = file.WriteString(`{"type":"user","cwd":"/code/half-writ`)
	_ = file.Close()
	_ = index.Refresh()
	if chats := index.ChatsRecording("/code/project-late"); len(chats) != 1 {
		t.Errorf("appended dir not found: %+v", chats)
	}
	if chats := index.ChatsRecording("/code/half-writ"); len(chats) != 0 {
		t.Error("a half-written line was read")
	}
	_ = os.Remove(path)
	_ = index.Refresh()
	if _, found := index.Get("growing"); found {
		t.Error("a deleted transcript is still indexed")
	}
}

func TestCountMentionsAcrossBufferBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.jsonl")
	needle := "/code/worktrees/routes-live-times"
	content := strings.Repeat("x", 4<<20-10) + needle + strings.Repeat(" "+needle, 2)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if count := claude.CountMentions(path, needle); count != 3 {
		t.Errorf("CountMentions = %d; want 3", count)
	}
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
