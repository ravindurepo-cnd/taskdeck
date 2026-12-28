package app

import (
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// twoChatTask is a code task with a main chat and an "api fix" chat in its own folder; the api
// fix chat has just finished a turn and the fake summary model answers reply.
func twoChatTask(t *testing.T, application *App, reply string, edit func(*store.Chat)) (*store.Task, *[]Notification) {
	t.Helper()
	sent := recordNotifications(application)
	mainFolder, subFolder := t.TempDir(), t.TempDir()
	sub := store.Chat{ID: "c2", Name: "api fix", Agent: store.AgentClaude, SessionID: secondSessionID, Directory: subFolder,
		Surface: store.SurfaceTmux, LastActivity: testNow.Add(-time.Hour), ParentChat: "c1"}
	if edit != nil {
		edit(&sub)
	}
	task := taskWithChats(t, application, "Track 860",
		store.Chat{ID: "c1", Name: "main", Main: true, Agent: store.AgentClaude, SessionID: firstSessionID,
			Directory: mainFolder, Surface: store.SurfaceTmux, LastActivity: testNow.Add(-time.Hour)}, sub)
	task.Worktree = &mainFolder
	_ = application.Store.Save(task)
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, subFolder, secondSessionID,
		claudetest.UserPrompt("push it", testNow.Add(-3*time.Minute)),
		claudetest.AgentText("Pushed. CircleCI is ready: release the hold.", testNow.Add(-time.Minute), "end_turn")))
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		switch {
		case strings.Contains(command.String(), "--model haiku"):
			if !strings.Contains(command.Stdin, "Chat: api fix") || !strings.Contains(command.Stdin, "release the hold") {
				t.Errorf("reading input = %q", command.Stdin)
			}
			return reply, nil
		case len(command.Arguments) > 0 && command.Arguments[0] == "agents":
			return "[]", nil
		}
		return "", nil
	}
	return task, sent
}

func chatNamed(t *testing.T, application *App, taskID, chatID string) store.Chat {
	t.Helper()
	_, chat, err := application.chatByID(taskID, chatID)
	if err != nil {
		t.Fatal(err)
	}
	return chat
}

func TestReadingLandsOnTheChat(t *testing.T) {
	application := newTestApp(t)
	task, _ := twoChatTask(t, application, `{"status": "CircleCI is ready", "next_action": "Release the hold",
		"whose_move": "me", "waiting_on": "", "check_back_minutes": null}`, nil)
	refreshAndWait(t, application)
	chat := chatNamed(t, application, task.ID, "c2")
	if !chat.NeedsMe || chat.NextAction != "Release the hold" || chat.StatusLine != "CircleCI is ready" || chat.WhoseMove != MoveMine {
		t.Errorf("chat = %+v", chat)
	}
	if updated := loadTask(t, application, task.ID); updated.NextAction != "" || updated.NeedsMe {
		t.Errorf("the reading changed the task: %+v", updated)
	}
}

func TestReadingCheckBackIsPerChat(t *testing.T) {
	application := newTestApp(t)
	task, sent := twoChatTask(t, application, `{"status": "Waiting for CircleCI", "next_action": "",
		"whose_move": "others", "waiting_on": "CircleCI", "check_back_minutes": 15}`, nil)
	refreshAndWait(t, application)
	chat := chatNamed(t, application, task.ID, "c2")
	if chat.NeedsMe || chat.WaitingOn != "CircleCI" || chat.CheckBackAt == nil || !chat.CheckBackAt.Equal(testNow.Add(15*time.Minute)) {
		t.Errorf("chat = %+v", chat)
	}
	if updated := loadTask(t, application, task.ID); updated.WakeAt != nil {
		t.Errorf("task wake time set: %+v", updated.WakeAt)
	}
	if len(*sent) != 0 {
		t.Errorf("a waiting chat alerted: %+v", *sent)
	}
}

func TestStaleChatReadingIsRefused(t *testing.T) {
	application := newTestApp(t)
	task, _ := twoChatTask(t, application, "", func(chat *store.Chat) {
		chat.ReadingBasedOn, chat.StatusLine = testNow, "my newer status"
	})
	if _, _, err := application.applyChatReading(task.ID, "c2", Reading{Status: "older words", WhoseMove: MoveMine},
		testNow.Add(-time.Minute), "summary"); err == nil {
		t.Error("a reading of an older turn was applied")
	}
	if chat := chatNamed(t, application, task.ID, "c2"); chat.StatusLine != "my newer status" || chat.NeedsMe {
		t.Errorf("chat = %+v", chat)
	}
}

func TestAlertNamesTheChatWhenThereAreSeveral(t *testing.T) {
	application := newTestApp(t)
	_, sent := twoChatTask(t, application, `{"status": "ready", "next_action": "Release the hold",
		"whose_move": "me", "waiting_on": "", "check_back_minutes": null}`, nil)
	refreshAndWait(t, application)
	if len(*sent) != 1 || (*sent)[0].Subtitle != "Track 860: your move (api fix)" || (*sent)[0].Body != "Release the hold" {
		t.Errorf("sent = %+v", *sent)
	}
}

func TestOrcaChatsGetNoYourMoveAlertWhileOrcaRuns(t *testing.T) {
	application := newTestApp(t)
	task, sent := twoChatTask(t, application, `{"status": "ready", "next_action": "Release the hold",
		"whose_move": "me", "waiting_on": "", "check_back_minutes": null}`, func(chat *store.Chat) {
		chat.Surface = store.SurfaceOrca
	})
	previous := fakeRunnerOf(application).Respond
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "orca" && len(command.Arguments) > 0 && command.Arguments[0] == "status" {
			return orcaRunning, nil
		}
		return previous(command)
	}
	refreshAndWait(t, application)
	if len(*sent) != 0 {
		t.Errorf("Orca already alerts for its chats: %+v", *sent)
	}
	if chat := chatNamed(t, application, task.ID, "c2"); !chat.NeedsMe {
		t.Errorf("the chat should still need you: %+v", chat)
	}
}

func TestChatCheckBackAlertsOnce(t *testing.T) {
	application := newTestApp(t)
	passed := testNow.Add(-time.Minute)
	task, sent := twoChatTask(t, application, `{"status": "x", "whose_move": "agent"}`, func(chat *store.Chat) {
		chat.CheckBackAt, chat.NextAction, chat.ReadingBasedOn = &passed, "Look at CircleCI", testNow
	})
	_ = task
	refreshAndWait(t, application)
	refreshAndWait(t, application)
	var checkBacks []Notification
	for _, notification := range *sent {
		if strings.Contains(notification.Subtitle, "time to check back") {
			checkBacks = append(checkBacks, notification)
		}
	}
	if len(checkBacks) != 1 || checkBacks[0].Subtitle != "Track 860 (api fix): time to check back" ||
		checkBacks[0].Body != "Look at CircleCI" {
		t.Errorf("check-back alerts = %+v", checkBacks)
	}
}

func TestPlainWordUpdateStampsStatusAt(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Reply to Priya"})
	updated, err := application.LogUpdate(task.ID, UpdateRequest{Text: "sent the draft", Turn: TurnOthers})
	if err != nil || !updated.StatusAt.Equal(testNow) {
		t.Errorf("updated = %+v, err = %v", updated, err)
	}
}
