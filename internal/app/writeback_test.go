package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// orcaTaskForWriteBack is a task whose one chat runs in Orca, with Orca answering.
func orcaTaskForWriteBack(t *testing.T, application *App, edit func(*store.Chat)) (*store.Task, string) {
	t.Helper()
	folder := t.TempDir()
	chat := store.Chat{ID: "c1", Name: "main", Main: true, Agent: store.AgentClaude, SessionID: firstSessionID, Directory: folder,
		Surface: store.SurfaceOrca, StatusLine: "CI is green", NextAction: "Merge the PR", LastActivity: testNow.Add(-time.Hour),
		ReadingBasedOn: testNow.Add(-time.Hour)}
	if edit != nil {
		edit(&chat)
	}
	task := taskWithChats(t, application, "Track 860", chat)
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		switch {
		case command.Name == "orca" && strings.HasPrefix(strings.Join(command.Arguments, " "), "status"):
			return `{"ok":true,"result":{"runtime":{"reachable":true}}}`, nil
		case command.Name == "orca":
			return `{"ok":true,"result":{}}`, nil
		case len(command.Arguments) > 0 && command.Arguments[0] == "agents":
			return "[]", nil
		}
		return "", nil
	}
	return task, folder
}

func countCommands(application *App, fragment string) int {
	count := 0
	for _, line := range fakeRunnerOf(application).CommandLines() {
		if strings.Contains(line, fragment) {
			count++
		}
	}
	return count
}

func TestCommentWrittenOnlyWhenItChanges(t *testing.T) {
	application := newTestApp(t)
	_, folder := orcaTaskForWriteBack(t, application, nil)
	refreshAndWait(t, application)
	refreshAndWait(t, application)
	want := "orca worktree set --worktree path:" + folder + " --comment CI is green · next: Merge the PR --json"
	if count := countCommands(application, want); count != 1 {
		t.Errorf("comment written %d times; commands:\n%s", count, strings.Join(fakeRunnerOf(application).CommandLines(), "\n"))
	}
}

func TestUnreadSetOncePerNeed(t *testing.T) {
	application := newTestApp(t)
	task, _ := orcaTaskForWriteBack(t, application, func(chat *store.Chat) { chat.NeedsMe = true })
	refreshAndWait(t, application)
	refreshAndWait(t, application)
	if count := countCommands(application, "--unread"); count != 1 {
		t.Errorf("unread set %d times", count)
	}
	chat := chatNamed(t, application, task.ID, "c1")
	chat.LastActivity = testNow.Add(-time.Minute)
	_ = application.saveChat(task.ID, chat)
	refreshAndWait(t, application)
	if count := countCommands(application, "--unread"); count != 2 {
		t.Errorf("a new need should set unread again; set %d times", count)
	}
}

func TestNeverMarksRead(t *testing.T) {
	application := newTestApp(t)
	orcaTaskForWriteBack(t, application, func(chat *store.Chat) { chat.NeedsMe = true })
	refreshAndWait(t, application)
	if count := countCommands(application, " --read"); count != 0 {
		t.Errorf("taskdeck cleared Orca's unread dot %d times", count)
	}
}

func TestDoneMarksOrcaWorkspaceCompleted(t *testing.T) {
	application := newTestApp(t)
	task, folder := orcaTaskForWriteBack(t, application, nil)
	if _, err := application.Done(task.ID); err != nil {
		t.Fatal(err)
	}
	if count := countCommands(application, "orca worktree set --worktree path:"+folder+" --workspace-status completed"); count != 1 {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
}

func TestOnlyOneProcessDoesBackgroundWork(t *testing.T) {
	first := newTestApp(t)
	second := newTestApp(t)
	second.Home = first.Home
	if !first.holdBackgroundWork() {
		t.Fatal("the first process should get the background work")
	}
	if second.holdBackgroundWork() {
		t.Error("a second process got the background work too")
	}
	first.ReleaseBackgroundWork()
	if !second.holdBackgroundWork() {
		t.Error("the second process should take over once the first lets go")
	}
	second.ReleaseBackgroundWork()
}

func TestRefreshWithoutTheLockSkipsSync(t *testing.T) {
	holder := newTestApp(t)
	follower := newTestApp(t)
	follower.Home, follower.Store = holder.Home, holder.Store
	if !holder.holdBackgroundWork() {
		t.Fatal("no lock")
	}
	defer holder.ReleaseBackgroundWork()
	taskWithChats(t, follower, "Track 860", store.Chat{ID: "c1", Name: "main", Main: true, SessionID: firstSessionID})
	board, err := follower.RefreshHome(context.Background())
	if err != nil || len(board.Sections) != 3 {
		t.Fatalf("board = %+v, err = %v", board, err)
	}
	if count := countCommands(follower, "agents --json"); count != 0 {
		t.Errorf("a process without the lock synced chats")
	}
}
