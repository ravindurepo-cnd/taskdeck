package store

import (
	"os"
	"testing"
	"time"
)

func taskWithLinks(t *testing.T, taskStore *Store, task Task, sessionIDs ...string) *Task {
	t.Helper()
	if err := taskStore.Create(&task, now); err != nil {
		t.Fatal(err)
	}
	for index, sessionID := range sessionIDs {
		link := SessionLink{SessionID: sessionID, Created: now.Add(time.Duration(index) * time.Minute),
			Worktree: "/work/" + sessionID}
		if err := taskStore.LinkSession(task.ID, link); err != nil {
			t.Fatal(err)
		}
	}
	return &task
}

func migratedChats(t *testing.T, taskStore *Store, taskID string) []Chat {
	t.Helper()
	wrote, err := taskStore.MigrateToChats(taskID)
	if err != nil || !wrote {
		t.Fatalf("wrote = %v, err = %v", wrote, err)
	}
	chats, err := taskStore.LoadChats(taskID)
	if err != nil {
		t.Fatal(err)
	}
	return chats
}

func TestMigrateMakesThePickedSessionMain(t *testing.T) {
	taskStore := New(t.TempDir())
	task := taskWithLinks(t, taskStore, Task{Title: "Picked", ChatSession: "s2"}, "s1", "s2", "s3")
	chats := migratedChats(t, taskStore, task.ID)
	if len(chats) != 3 {
		t.Fatalf("chats = %+v", chats)
	}
	for _, chat := range chats {
		isPicked := chat.SessionID == "s2"
		if chat.Main != isPicked || chat.Retired == isPicked {
			t.Errorf("chat %s: main=%v retired=%v", chat.SessionID, chat.Main, chat.Retired)
		}
		if chat.Agent != AgentClaude || chat.Surface != SurfaceTmux || chat.Directory != "/work/"+chat.SessionID {
			t.Errorf("chat %+v", chat)
		}
	}
	main, _ := MainChat(chats)
	if main.Name != "main" {
		t.Errorf("main name = %q", main.Name)
	}
}

func TestMigrateFallsBackToTheNewestLink(t *testing.T) {
	taskStore := New(t.TempDir())
	task := taskWithLinks(t, taskStore, Task{Title: "Newest"}, "s1", "s2", "s3")
	main, ok := MainChat(migratedChats(t, taskStore, task.ID))
	if !ok || main.SessionID != "s3" {
		t.Errorf("main = %+v", main)
	}
}

func TestMigrateCopiesTheTaskReadingToMain(t *testing.T) {
	taskStore := New(t.TempDir())
	wake := now.Add(time.Hour)
	task := taskWithLinks(t, taskStore, Task{Title: "Reading", StatusLine: "CI green", NextAction: "Merge",
		WaitingOn: "", NeedsMe: true, WakeAt: &wake, AgentState: AgentWorking}, "s1")
	main, _ := MainChat(migratedChats(t, taskStore, task.ID))
	if main.StatusLine != "CI green" || main.NextAction != "Merge" || !main.NeedsMe || main.State != ChatWorking ||
		main.CheckBackAt == nil || !main.CheckBackAt.Equal(wake) {
		t.Errorf("main = %+v", main)
	}

	parked := taskWithLinks(t, taskStore, Task{Title: "Parked", Parked: true, WakeAt: &wake}, "p1")
	parkedMain, _ := MainChat(migratedChats(t, taskStore, parked.ID))
	if parkedMain.CheckBackAt != nil || parkedMain.State != ChatIdle {
		t.Errorf("a parked task's wake time is not a chat check-back: %+v", parkedMain)
	}
}

func TestMigrateRunsOnce(t *testing.T) {
	taskStore := New(t.TempDir())
	task := taskWithLinks(t, taskStore, Task{Title: "Once"}, "s1")
	migratedChats(t, taskStore, task.ID)
	before, _ := os.ReadFile(taskStore.chatsPath(task.ID))
	wrote, err := taskStore.MigrateToChats(task.ID)
	after, _ := os.ReadFile(taskStore.chatsPath(task.ID))
	if wrote || err != nil || string(before) != string(after) {
		t.Errorf("second run: wrote=%v err=%v changed=%v", wrote, err, string(before) != string(after))
	}
}

func TestMigrateSkipsTasksWithoutLinks(t *testing.T) {
	taskStore := New(t.TempDir())
	task := createdTask(t, taskStore)
	wrote, err := taskStore.MigrateToChats(task.ID)
	if wrote || err != nil || taskStore.ChatsExist(task.ID) {
		t.Errorf("wrote=%v err=%v exists=%v", wrote, err, taskStore.ChatsExist(task.ID))
	}
}

func TestMigrateAllCoversEveryTask(t *testing.T) {
	taskStore := New(t.TempDir())
	first := taskWithLinks(t, taskStore, Task{Title: "First"}, "a1")
	second := taskWithLinks(t, taskStore, Task{Title: "Second"}, "b1")
	if errs := taskStore.MigrateAll(); len(errs) != 0 {
		t.Fatal(errs)
	}
	if !taskStore.ChatsExist(first.ID) || !taskStore.ChatsExist(second.ID) {
		t.Error("MigrateAll skipped a task")
	}
}
