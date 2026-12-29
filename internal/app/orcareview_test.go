package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func chatWithOrcaSession(chats []store.Chat, session string) (store.Chat, bool) {
	for _, chat := range chats {
		if chat.OrcaSession == session {
			return chat, true
		}
	}
	return store.Chat{}, false
}

func TestBroughtInChatTakesItsLiveTranscriptNotAnOldOne(t *testing.T) {
	application, _, lists, _ := orcaTaskFixture(t, nil)
	loose := t.TempDir()
	lists.worktrees = append(lists.worktrees, loose)
	task, err := application.BringIn(context.Background(), OrcaWorktree{Path: loose, Name: "fix vpn"})
	if err != nil {
		t.Fatal(err)
	}
	lists.agents = `{"orcaSessionId":"v1","kind":"chat","agent":"claude","state":"waiting","worktreeId":"r::` + loose + `","title":"vpn"}`
	claudetest.Write(t, application.ClaudeProjectsRoot, loose, "old-session",
		claudetest.UserPrompt("old work", testNow.Add(-72*time.Hour)), claudetest.AgentText("Done.", testNow.Add(-72*time.Hour), "end_turn"))
	claudetest.Write(t, application.ClaudeProjectsRoot, loose, "live-session",
		claudetest.UserPrompt("vpn", testNow.Add(-2*time.Minute)), claudetest.AgentText("Working.", testNow.Add(-time.Minute), "end_turn"))
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	chats := chatsOf(t, application, task.ID)
	if found, _ := chatWithOrcaSession(chats, "v1"); found.SessionID != "live-session" {
		t.Errorf("the Orca chat took %q; chats = %+v", found.SessionID, chats)
	}
}

func TestTwoNewChatsInOneFolderEachGetTheirOwnTranscript(t *testing.T) {
	application, task, _, folder := orcaChatFixture(t, func(chat *store.Chat) { chat.SessionID = "main-session" })
	_ = application.updateChats(task.ID, func(chats []store.Chat) ([]store.Chat, error) {
		for _, name := range []string{"first", "second"} {
			created := testNow.Add(-10 * time.Minute)
			if name == "second" {
				created = testNow.Add(-5 * time.Minute)
			}
			chats = append(chats, store.Chat{ID: store.NextChatID(chats), Name: name, Agent: store.AgentClaude, Directory: folder,
				Created: created, Surface: store.SurfaceOrca, SessionPending: true, ParentChat: "c1"})
		}
		return chats, nil
	})
	claudetest.Write(t, application.ClaudeProjectsRoot, folder, "second-session",
		claudetest.UserPrompt("second", testNow.Add(-4*time.Minute)), claudetest.AgentText("ok", testNow.Add(-4*time.Minute), "end_turn"))
	claudetest.Write(t, application.ClaudeProjectsRoot, folder, "first-session",
		claudetest.UserPrompt("first", testNow.Add(-9*time.Minute)), claudetest.AgentText("ok", testNow.Add(-time.Minute), "end_turn"))
	application.LinkNewSessions(*task)
	for _, chat := range chatsOf(t, application, task.ID) {
		if chat.Name != "main" && chat.SessionID != chat.Name+"-session" {
			t.Errorf("chat %s took %q", chat.Name, chat.SessionID)
		}
	}
}

func TestChatsSavedBeforePanesAreNotAddedTwice(t *testing.T) {
	application, task, lists, folder := orcaTaskFixture(t, func(chat *store.Chat) {
		chat.OrcaTerminal, chat.SessionID = "term_old", "s-old"
	})
	lists.terminals = `{"handle":"term_old","tabId":"tab-o","leafId":"leaf-o","worktreePath":"` + folder + `"}`
	lists.agents = `{"orcaSessionId":null,"kind":"terminal","agent":"claude","state":"waiting","worktreeId":"r::` + folder + `","paneKey":"tab-o:leaf-o","title":"✳ main"}`
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if chats := chatsOf(t, application, task.ID); len(chats) != 1 || chats[0].OrcaPane != "tab-o:leaf-o" {
		t.Errorf("chats = %+v", chats)
	}
}

func TestOpenWithAnUnreadableTabListOpensNothing(t *testing.T) {
	application, task, host, _ := orcaChatFixture(t, func(chat *store.Chat) {
		chat.OrcaPane, chat.OrcaSession, chat.SessionID = "tab-1:leaf-1", "o1", "s1"
	})
	host.places["o1"] = `{"orcaSessionId":"o1","kind":"terminal","paneKey":"tab-1:leaf-1"}`
	base := host.respond
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if strings.HasPrefix(command.String(), "orca terminal list") {
			return "", errors.New("orca: timed out")
		}
		return base(command)
	}
	_, err := application.OpenChat(context.Background(), task.ID, "c1", true)
	if err == nil || !strings.Contains(err.Error(), "could not read Orca's tabs") {
		t.Errorf("err = %v", err)
	}
	if _, created := ranOrca(application, "terminal create"); created {
		t.Error("opened a second tab on a running conversation")
	}
}

func TestDeleteNeverRemovesAMainCheckoutOrAnotherTasksFolder(t *testing.T) {
	application, other, lists, shared := orcaTaskFixture(t, nil)
	main := t.TempDir()
	lists.worktrees, lists.mains = append(lists.worktrees, main), []string{main}
	var tasks []*store.Task
	for _, folder := range []string{main, shared} {
		tasks = append(tasks, orcaWorktreeTask(t, application, folder))
	}
	for _, task := range tasks {
		if _, err := application.Delete(context.Background(), task.ID); err == nil || !strings.Contains(err.Error(), "its worktree is kept") {
			t.Errorf("%s: err = %v", *task.Worktree, err)
		}
	}
	if _, removed := ranOrca(application, "worktree rm"); removed {
		t.Errorf("removed a folder that is not the task's own; commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if _, err := application.Store.Load(other.ID); err != nil {
		t.Error("the other task was touched")
	}
}
