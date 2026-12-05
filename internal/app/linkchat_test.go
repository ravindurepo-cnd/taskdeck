package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/store"
)

func TestChatsToLinkPutsChatsMentioningTheWorktreeFirst(t *testing.T) {
	application := newTestApp(t)
	worktree := "/code/worktrees/routes-live-times"
	task := createTask(t, application, store.Task{Title: "Routes", Kind: store.KindCode, Worktree: &worktree})
	quiet := claudetest.Write(t, application.ClaudeProjectsRoot, "/code/other", "quiet",
		claudetest.UserPrompt("unrelated", testNow))
	orca := claudetest.Write(t, application.ClaudeProjectsRoot, "/orca/S-W-route-522", "orca-chat",
		claudetest.UserPrompt("cd "+worktree+" && run tests in "+worktree, testNow))
	newer, older := time.Now(), time.Now().Add(-time.Hour)
	_ = os.Chtimes(quiet, newer, newer)
	_ = os.Chtimes(orca, older, older)
	choices, err := application.ChatsToLink(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(choices) != 2 || choices[0].Chat.SessionID != "orca-chat" || choices[0].Mentions != 2 ||
		choices[1].Chat.SessionID != "quiet" {
		t.Errorf("choices = %+v", choices)
	}
}

func TestLinkChatToTaskReadsItStraightAway(t *testing.T) {
	application := newTestApp(t)
	worktree := "/code/worktrees/routes-live-times"
	task := createTask(t, application, store.Task{Title: "Routes", Kind: store.KindCode, Worktree: &worktree,
		StatusLine: adoptedWithoutSession})
	claudetest.Write(t, application.ClaudeProjectsRoot, "/orca/S-W-route-522", "orca-chat",
		claudetest.UserPrompt("work on "+worktree, testNow.Add(-3*time.Hour)),
		claudetest.AgentText("CircleCI is ready. Release the hold?", testNow.Add(-2*time.Hour), "end_turn"))
	linked, err := application.LinkChatToTask(task.ID, "orca-chat")
	if err != nil {
		t.Fatal(err)
	}
	links, _ := application.Store.Sessions(task.ID)
	if len(links) != 1 || links[0].Worktree != "/orca/S-W-route-522" {
		t.Errorf("links = %+v", links)
	}
	if linked.StatusLine != "CircleCI is ready. Release the hold?" {
		t.Errorf("status = %q", linked.StatusLine)
	}
	if _, err := application.LinkChatToTask(task.ID, "gone"); err == nil || !strings.Contains(err.Error(), "no longer on disk") {
		t.Errorf("err = %v", err)
	}
}
