package store

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func createdTask(t *testing.T, taskStore *Store) *Task {
	t.Helper()
	task := &Task{Title: "With chats"}
	if err := taskStore.Create(task, now); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestSaveAndLoadChatsRoundTrip(t *testing.T) {
	taskStore := New(t.TempDir())
	task := createdTask(t, taskStore)
	checkBack := now.Add(15 * time.Minute).UTC()
	chats := []Chat{
		{ID: "c1", Name: "main", Main: true, Agent: AgentClaude, SessionID: "s1", Directory: "/work/a",
			Created: now.UTC(), Surface: SurfaceTmux, State: ChatDone, LastActivity: now.UTC(), NeedsMe: true,
			StatusLine: "ready", NextAction: "Review the PR", WhoseMove: "me"},
		{ID: "c2", Name: "api fix", Agent: AgentClaude, SessionID: "s2", PreviousSessions: []string{"s0"},
			Directory: "/work/b", Branch: "api-fix", ParentChat: "c1", Created: now.UTC(), Surface: SurfaceOrca,
			OrcaWorkspace: "repo-1::/work/b", State: ChatBlocked, WaitingFor: "permission prompt",
			CheckBackAt: &checkBack, ReadingBasedOn: now.UTC()},
	}
	if err := taskStore.SaveChats(task.ID, chats); err != nil {
		t.Fatal(err)
	}
	loaded, err := taskStore.LoadChats(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded, chats) {
		t.Errorf("loaded = %+v\nwant   %+v", loaded, chats)
	}
	if !taskStore.ChatsExist(task.ID) {
		t.Error("ChatsExist should be true after SaveChats")
	}
}

func TestLoadChatsMissingFileIsEmpty(t *testing.T) {
	taskStore := New(t.TempDir())
	task := createdTask(t, taskStore)
	chats, err := taskStore.LoadChats(task.ID)
	if chats != nil || err != nil {
		t.Errorf("chats = %v, err = %v", chats, err)
	}
	if taskStore.ChatsExist(task.ID) {
		t.Error("ChatsExist should be false without chats.json")
	}
}

func TestLoadChatsUnreadableFileIsAnError(t *testing.T) {
	taskStore := New(t.TempDir())
	task := createdTask(t, taskStore)
	if err := os.WriteFile(filepath.Join(taskStore.Dir(task.ID), "chats.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := taskStore.LoadChats(task.ID); err == nil || !strings.Contains(err.Error(), "chats.json") {
		t.Errorf("err = %v", err)
	}
}

func TestNextChatIDFollowsTheHighest(t *testing.T) {
	if id := NextChatID(nil); id != "c1" {
		t.Errorf("NextChatID(nil) = %q", id)
	}
	if id := NextChatID([]Chat{{ID: "c1"}, {ID: "c4"}}); id != "c5" {
		t.Errorf("NextChatID = %q", id)
	}
}

func TestLiveAndMainChatSkipRetired(t *testing.T) {
	chats := []Chat{{ID: "c1", Main: true, Retired: true}, {ID: "c2"}}
	if live := LiveChats(chats); len(live) != 1 || live[0].ID != "c2" {
		t.Errorf("LiveChats = %+v", live)
	}
	if _, ok := MainChat(chats); ok {
		t.Error("a retired main chat should not count as main")
	}
	if main, ok := MainChat([]Chat{{ID: "c1"}, {ID: "c2", Main: true}}); !ok || main.ID != "c2" {
		t.Errorf("MainChat = %+v, %v", main, ok)
	}
}

func TestBriefsDirIsInsideTheTask(t *testing.T) {
	taskStore := New(t.TempDir())
	if dir := taskStore.BriefsDir("20261205-002900.000"); dir != filepath.Join(taskStore.Dir("20261205-002900.000"), "briefs") {
		t.Errorf("BriefsDir = %q", dir)
	}
}
