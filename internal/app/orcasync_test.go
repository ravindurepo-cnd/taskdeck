package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// orcaLists answers Orca's worktree, agent and terminal lists; up false means Orca is not running.
type orcaLists struct {
	up        bool
	worktrees []string
	agents    string
	terminals string
}

func (lists *orcaLists) respond(command runner.Command) (string, error) {
	if command.Name != "orca" {
		return "", nil
	}
	if !lists.up {
		return "", errors.New("orca: not running")
	}
	switch strings.Join(command.Arguments[:2], " ") {
	case "status --json":
		return orcaRunning, nil
	case "worktree ps":
		var rows []string
		for _, path := range lists.worktrees {
			rows = append(rows, `{"worktreeId":"r::`+path+`","path":"`+path+`"}`)
		}
		return `{"ok":true,"result":{"worktrees":[` + strings.Join(rows, ",") + `]}}`, nil
	case "agent list":
		return `{"ok":true,"result":{"agents":[` + lists.agents + `]}}`, nil
	case "terminal list":
		return `{"ok":true,"result":{"terminals":[` + lists.terminals + `]}}`, nil
	}
	return `{"ok":true,"result":{}}`, nil
}

func orcaTaskFixture(t *testing.T, edit func(*store.Chat)) (*App, *store.Task, *orcaLists, string) {
	t.Helper()
	application := newTestApp(t)
	lists := &orcaLists{up: true}
	fakeRunnerOf(application).Respond = lists.respond
	task, folder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Surface = store.SurfaceOrca
		if edit != nil {
			edit(chat)
		}
	})
	lists.worktrees = []string{folder}
	return application, task, lists, folder
}

func TestChatsStartedInOrcaAppear(t *testing.T) {
	application, task, lists, folder := orcaTaskFixture(t, func(chat *store.Chat) { chat.OrcaPane = "tab-m:leaf-m" })
	lists.agents = `{"orcaSessionId":"8c06","kind":"chat","agent":"claude","state":"done","worktreeId":"r::` + folder + `","paneKey":"structured-agent-session-8c06:6f35","title":"Fix the bug"},` +
		`{"orcaSessionId":"m1","kind":"terminal","agent":"claude","state":"working","worktreeId":"r::` + folder + `","paneKey":"tab-m:leaf-m","title":"main"}`
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	chats := chatsOf(t, application, task.ID)
	if len(chats) != 2 {
		t.Fatalf("chats = %+v", chats)
	}
	added := chats[1]
	if added.Name != "Fix the bug" || added.OrcaSession != "8c06" || added.OrcaKind != "chat" || added.Surface != store.SurfaceOrca ||
		added.ParentChat != "c1" || !added.SessionPending {
		t.Errorf("added = %+v", added)
	}
	if loaded := loadTask(t, application, task.ID); !loaded.InOrca {
		t.Error("the task was not marked as one Orca lists")
	}
}

func TestRemovedWorktreeMovesTheTaskToHistory(t *testing.T) {
	application, task, lists, folder := orcaTaskFixture(t, nil)
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	lists.worktrees = nil
	_ = os.RemoveAll(folder)
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := application.Store.Load(task.ID); err == nil {
		t.Error("the task is still live")
	}
	archived := false
	for _, old := range application.Store.ListArchived() {
		archived = archived || old.ID == task.ID
	}
	if !archived {
		t.Error("the task is not in history")
	}
}

func TestAChatMissingOnceIsKept(t *testing.T) {
	application, task, lists, folder := orcaTaskFixture(t, nil)
	putChat(t, application, task.ID, store.Chat{ID: "c2", Name: "side", Directory: folder, Surface: store.SurfaceOrca,
		OrcaSession: "gone", OrcaKind: "chat", ParentChat: "c1", Created: testNow})
	lists.agents = ""
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	chat := chatsOf(t, application, task.ID)[1]
	if chat.Retired || chat.OrcaMissingSince == nil {
		t.Errorf("chat = %+v", chat)
	}
}

func TestAChatClosedInOrcaIsRetired(t *testing.T) {
	application, task, _, folder := orcaTaskFixture(t, nil)
	missing := testNow.Add(-2 * time.Minute)
	putChat(t, application, task.ID, store.Chat{ID: "c2", Name: "side", Directory: folder, Surface: store.SurfaceOrca,
		OrcaSession: "gone", OrcaKind: "chat", ParentChat: "c1", Created: testNow, OrcaMissingSince: &missing})
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if chat := chatsOf(t, application, task.ID)[1]; !chat.Retired {
		t.Errorf("chat = %+v", chat)
	}
	if main := chatsOf(t, application, task.ID)[0]; main.Retired {
		t.Error("the main chat was retired")
	}
}

func TestATerminalChatWhoseTabIsOpenIsKept(t *testing.T) {
	application, task, lists, folder := orcaTaskFixture(t, nil)
	missing := testNow.Add(-2 * time.Minute)
	putChat(t, application, task.ID, store.Chat{ID: "c2", Name: "side", Directory: folder, Surface: store.SurfaceOrca,
		OrcaPane: "tab-s:leaf-s", OrcaKind: "terminal", ParentChat: "c1", Created: testNow, OrcaMissingSince: &missing})
	lists.terminals = `{"handle":"term_s","tabId":"tab-s","leafId":"leaf-s","worktreePath":"` + folder + `"}`
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if chat := chatsOf(t, application, task.ID)[1]; chat.Retired || chat.OrcaMissingSince != nil {
		t.Errorf("chat = %+v", chat)
	}
}

func TestSyncWithOrcaDownChangesNothing(t *testing.T) {
	application, task, lists, folder := orcaTaskFixture(t, nil)
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	lists.up = false
	_ = os.RemoveAll(folder)
	missing := testNow.Add(-2 * time.Minute)
	putChat(t, application, task.ID, store.Chat{ID: "c2", Name: "side", Directory: folder, Surface: store.SurfaceOrca,
		OrcaSession: "gone", OrcaKind: "chat", ParentChat: "c1", Created: testNow, OrcaMissingSince: &missing})
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := application.Store.Load(task.ID); err != nil {
		t.Error("the task left while Orca was down")
	}
	if chat := chatsOf(t, application, task.ID)[1]; chat.Retired {
		t.Error("a chat was retired while Orca was down")
	}
}

func TestWalkthroughTabsAreNotChats(t *testing.T) {
	application, task, lists, folder := orcaTaskFixture(t, func(chat *store.Chat) { chat.WalkPane = "tab-w:leaf-w" })
	lists.agents = `{"orcaSessionId":"w1","kind":"terminal","agent":"claude","state":"done","worktreeId":"r::` + folder + `","paneKey":"tab-w:leaf-w","title":"walk"}`
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if chats := chatsOf(t, application, task.ID); len(chats) != 1 {
		t.Errorf("chats = %+v", chats)
	}
	_ = context.Background()
}
