package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

const (
	firstSessionID  = "11111111-1111-4111-8111-111111111111"
	secondSessionID = "22222222-2222-4222-8222-222222222222"
)

// codeTaskWithMainChat creates a code task in its own worktree with one live main chat.
func codeTaskWithMainChat(t *testing.T, application *App, parked bool, edit func(*store.Chat)) (*store.Task, string) {
	t.Helper()
	worktree := t.TempDir()
	task := createTask(t, application, store.Task{Title: "Track 860", Kind: store.KindCode, Worktree: &worktree, Parked: parked})
	chat := store.Chat{ID: "c1", Name: "main", Main: true, Agent: store.AgentClaude, SessionID: firstSessionID,
		Directory: worktree, Surface: store.SurfaceTmux, State: store.ChatIdle, LastActivity: testNow.Add(-2 * time.Hour)}
	if edit != nil {
		edit(&chat)
	}
	if err := application.Store.SaveChats(task.ID, []store.Chat{chat}); err != nil {
		t.Fatal(err)
	}
	return task, worktree
}

// answerAgentsAndProcesses makes the fake runner answer claude agents --json and ps.
func answerAgentsAndProcesses(application *App, agentsJSON, processes string) {
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		switch {
		case len(command.Arguments) > 0 && command.Arguments[0] == "agents":
			return agentsJSON, nil
		case command.Name == "ps":
			return processes, nil
		}
		return "", nil
	}
}

// mainChatOf migrates the task's session links if needed and returns its main chat.
func mainChatOf(t *testing.T, application *App, taskID string) store.Chat {
	t.Helper()
	chats, err := application.loadChats(taskID)
	if err != nil {
		t.Fatal(err)
	}
	main, ok := store.MainChat(chats)
	if !ok {
		t.Fatalf("no main chat: %+v", chats)
	}
	return main
}

func chatsOf(t *testing.T, application *App, taskID string) []store.Chat {
	t.Helper()
	chats, err := application.Store.LoadChats(taskID)
	if err != nil {
		t.Fatal(err)
	}
	return chats
}

func TestClearContinuesTheSameChat(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithMainChat(t, application, false, nil)
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, worktree, firstSessionID,
		claudetest.UserPrompt("start", testNow.Add(-3*time.Hour)),
		claudetest.AgentText("done", testNow.Add(-2*time.Hour), "end_turn")))
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, secondSessionID,
		claudetest.UserPrompt("after /clear", testNow.Add(-30*time.Minute)),
		claudetest.AgentText("ok", testNow.Add(-29*time.Minute), "end_turn"))
	answerAgentsAndProcesses(application, "[]", "")
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	chats := chatsOf(t, application, task.ID)
	if len(chats) != 1 || chats[0].SessionID != secondSessionID || len(chats[0].PreviousSessions) != 1 ||
		chats[0].PreviousSessions[0] != firstSessionID {
		t.Errorf("chats = %+v", chats)
	}
	if !strings.Contains(eventNames(t, application, task.ID), "chat_continued") {
		t.Errorf("events = %s", eventNames(t, application, task.ID))
	}
}

func TestASecondAgentBecomesASubChat(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithMainChat(t, application, false, nil)
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, firstSessionID,
		claudetest.UserPrompt("start", testNow.Add(-3*time.Hour)))
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, secondSessionID,
		claudetest.Entry{"type": "ai-title", "aiTitle": "api fix"},
		claudetest.UserPrompt("fix the api", testNow.Add(-30*time.Minute)))
	answerAgentsAndProcesses(application, "[]", "/usr/local/bin/claude --resume "+firstSessionID+"\n")
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	chats := chatsOf(t, application, task.ID)
	if len(chats) != 2 || chats[0].SessionID != firstSessionID {
		t.Fatalf("chats = %+v", chats)
	}
	sub := chats[1]
	if sub.ID != "c2" || sub.SessionID != secondSessionID || sub.ParentChat != "c1" || sub.Name != "api fix" ||
		sub.Main || sub.Directory != worktree || sub.Surface != store.SurfaceTmux {
		t.Errorf("sub-chat = %+v", sub)
	}
}

func TestBlockedChatNeedsYouAndUnparks(t *testing.T) {
	application := newTestApp(t)
	task, _ := codeTaskWithMainChat(t, application, true, nil)
	answerAgentsAndProcesses(application,
		`[{"sessionId":"`+firstSessionID+`","kind":"background","state":"blocked","waitingFor":"permission prompt"}]`, "")
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	chat := chatsOf(t, application, task.ID)[0]
	if !chat.NeedsMe || chat.State != store.ChatBlocked || chat.WaitingFor != "permission prompt" {
		t.Errorf("chat = %+v", chat)
	}
	if loadTask(t, application, task.ID).Parked {
		t.Error("a chat that newly needs you should unpark its task")
	}
}

func TestTypingClearsTheNeed(t *testing.T) {
	application := newTestApp(t)
	task, _ := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.NeedsMe, chat.State = true, store.ChatDone
	})
	answerAgentsAndProcesses(application, `[{"sessionId":"`+firstSessionID+`","kind":"interactive","status":"busy"}]`, "")
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if chat := chatsOf(t, application, task.ID)[0]; chat.NeedsMe || chat.State != store.ChatWorking {
		t.Errorf("chat = %+v", chat)
	}
}

func TestFinishedTurnIsReported(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.ReadingBasedOn = testNow.Add(-time.Hour)
	})
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, worktree, firstSessionID,
		claudetest.UserPrompt("push it", testNow.Add(-20*time.Minute)),
		claudetest.AgentText("Pushed. CircleCI is ready.", testNow.Add(-10*time.Minute), "end_turn")))
	answerAgentsAndProcesses(application, "[]", "")
	result, err := application.Sync()
	if err != nil {
		t.Fatal(err)
	}
	if len(result.FinishedTurns) != 1 || result.FinishedTurns[0].Chat.ID != "c1" || result.FinishedTurns[0].Task.ID != task.ID {
		t.Fatalf("finished = %+v", result.FinishedTurns)
	}
	if chat := chatsOf(t, application, task.ID)[0]; chat.StatusLine != "Pushed. CircleCI is ready." || chat.State != store.ChatDone {
		t.Errorf("chat = %+v", chat)
	}
	if again, _ := application.Sync(); len(again.FinishedTurns) != 0 {
		t.Errorf("the same turn was reported twice: %+v", again.FinishedTurns)
	}
}

func TestFinishedTurnWithoutReadingsNeedsYouAtOnce(t *testing.T) {
	application := newTestApp(t)
	off := false
	application.Config.AutoSummary = &off
	task, worktree := codeTaskWithMainChat(t, application, false, nil)
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, worktree, firstSessionID,
		claudetest.AgentText("Your turn.", testNow.Add(-10*time.Minute), "end_turn")))
	answerAgentsAndProcesses(application, "[]", "")
	result, _ := application.Sync()
	if len(result.NowWaiting) != 1 || !chatsOf(t, application, task.ID)[0].NeedsMe {
		t.Errorf("waiting = %+v", result.NowWaiting)
	}
}

func TestSyncLeavesTaskJSONAloneWhenNothingParked(t *testing.T) {
	application := newTestApp(t)
	task, _ := codeTaskWithMainChat(t, application, false, nil)
	path := filepath.Join(application.Store.Dir(task.ID), "task.json")
	before, _ := os.ReadFile(path)
	answerAgentsAndProcesses(application, `[{"sessionId":"`+firstSessionID+`","kind":"interactive","status":"busy"}]`, "")
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Errorf("task.json changed:\n%s\n%s", before, after)
	}
}

func TestUnreadableChatsFileKeepsTheTaskAndTheFile(t *testing.T) {
	application := newTestApp(t)
	task, _ := codeTaskWithMainChat(t, application, false, nil)
	path := filepath.Join(application.Store.Dir(task.ID), "chats.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	answerAgentsAndProcesses(application, "[]", "")
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	board, err := application.LoadBoard()
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, section := range board.Sections {
		for _, ranked := range section.Tasks {
			listed = listed || ranked.Task.ID == task.ID
		}
	}
	if !listed || !strings.HasPrefix(board.Notes[task.ID], "chats.json unreadable") {
		t.Errorf("listed = %v, note = %q", listed, board.Notes[task.ID])
	}
	if data, _ := os.ReadFile(path); string(data) != "{" {
		t.Errorf("chats.json was rewritten: %q", data)
	}
}

func TestBoardRanksTasksByTheirChats(t *testing.T) {
	application := newTestApp(t)
	task, _ := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) { chat.NeedsMe = true })
	board, err := application.LoadBoard()
	if err != nil {
		t.Fatal(err)
	}
	needs := board.Sections[store.GroupNeedsYou].Tasks
	if len(needs) != 1 || needs[0].Task.ID != task.ID || len(needs[0].Chats) != 1 {
		t.Errorf("needs you = %+v", needs)
	}
}
