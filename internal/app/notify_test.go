package app

import (
	"context"
	"os"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
)

func recordNotifications(application *App) *[]Notification {
	var sent []Notification
	application.Notify = func(_ context.Context, notification Notification) error {
		sent = append(sent, notification)
		return nil
	}
	return &sent
}

func TestRefreshNotifiesOnceWhenAnAgentStartsWaiting(t *testing.T) {
	application := newTestApp(t)
	sent := recordNotifications(application)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	task.Parked = false
	_ = application.Store.Save(task)
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("fix it", testNow.Add(-2*time.Minute)),
		claudetest.AgentText("Fixed. Should I also add jitter?", testNow.Add(-time.Minute), "end_turn"))
	if _, err := application.RefreshHome(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := application.RefreshHome(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 || (*sent)[0].Subtitle != "Retry logic: your move" ||
		(*sent)[0].Body != "Fixed. Should I also add jitter?" {
		t.Fatalf("sent = %+v", *sent)
	}
	reopened := newTestApp(t)
	reopened.Home, reopened.Store = application.Home, application.Store
	reopened.ClaudeProjectsRoot = application.ClaudeProjectsRoot
	resent := recordNotifications(reopened)
	flagged := loadTask(t, reopened, task.ID)
	flagged.NeedsMe = false
	_ = reopened.Store.Save(flagged)
	if _, err := reopened.RefreshHome(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*resent) != 0 {
		t.Errorf("a restart re-sent %+v", *resent)
	}
}

func TestRefreshNotifiesWokenTasksOnce(t *testing.T) {
	application := newTestApp(t)
	sent := recordNotifications(application)
	passed := testNow.Add(-time.Minute)
	createTask(t, application, store.Task{Title: "Vendor reply", Parked: true, WakeAt: &passed,
		NextAction: "chase the vendor"})
	_, _ = application.RefreshHome(context.Background())
	_, _ = application.RefreshHome(context.Background())
	if len(*sent) != 1 || (*sent)[0].Subtitle != "Vendor reply woke up" || (*sent)[0].Body != "chase the vendor" {
		t.Errorf("sent = %+v", *sent)
	}
}

func TestNotificationsCanBeTurnedOff(t *testing.T) {
	application := newTestApp(t)
	off := false
	application.Config.Notifications = &off
	sent := recordNotifications(application)
	passed := testNow.Add(-time.Minute)
	createTask(t, application, store.Task{Title: "Quiet", Parked: true, WakeAt: &passed})
	_, _ = application.RefreshHome(context.Background())
	if len(*sent) != 0 {
		t.Errorf("sent = %+v", *sent)
	}
}

func TestRefreshUpdatesTheBarCountInsideTheWorkspace(t *testing.T) {
	application := newTestApp(t)
	application.Tmux.Inside = func() bool { return true }
	createTask(t, application, store.Task{Title: "Mine", NeedsMe: true})
	if _, err := application.RefreshHome(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := fakeRunnerOf(application).Find("tmux -L taskdeck set-option -g @taskdeck_needs ● 1 need you"); !ok {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
}

func TestOsascriptNotificationIsEscaped(t *testing.T) {
	fake := &runnertest.Fake{}
	notify := NotifyWithOsascript(fake)
	_ = notify(context.Background(), Notification{Subtitle: `PR "42"`, Body: "line one\nback\\slash"})
	command := fake.Commands()[0]
	expected := `display notification "line one back\\slash" with title "taskdeck" subtitle "PR \"42\""`
	if command.Name != "osascript" || command.Arguments[0] != "-e" || command.Arguments[1] != expected {
		t.Errorf("command = %v", command)
	}
}

func TestSummaryCacheRereadsOnlyChangedFiles(t *testing.T) {
	root := t.TempDir()
	path := claudetest.Write(t, root, "/work", "session-1",
		claudetest.AgentText("first", testNow, "end_turn"))
	cache := newSummaryCache()
	first, _ := cache.read(path)
	again, _ := cache.read(path)
	if first.LastAgentText != "first" || again.LastAgentText != "first" {
		t.Fatalf("summaries = %q, %q", first.LastAgentText, again.LastAgentText)
	}
	claudetest.Write(t, root, "/work", "session-1",
		claudetest.AgentText("first", testNow, "end_turn"),
		claudetest.AgentText("second, longer message", testNow.Add(time.Minute), "end_turn"))
	later := time.Now().Add(time.Second)
	_ = os.Chtimes(path, later, later)
	if updated, _ := cache.read(path); updated.LastAgentText != "second, longer message" {
		t.Errorf("cache kept a stale summary: %q", updated.LastAgentText)
	}
}
