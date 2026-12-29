package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

func TestMigratedParkedTaskStaysQuiet(t *testing.T) {
	application := newTestApp(t)
	sent := recordNotifications(application)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.AgentText("Old news, already read.", testNow.Add(-2*time.Hour), "end_turn")))
	refreshAndWait(t, application)
	if updated := loadTask(t, application, task.ID); !updated.Parked {
		t.Error("an old, already-read turn unparked the task")
	}
	if len(*sent) != 0 {
		t.Errorf("an old turn alerted: %+v", *sent)
	}
}

func TestReadingsRunAtMostTwoAtOnce(t *testing.T) {
	application := newTestApp(t)
	var running, highest int32
	release := make(chan struct{})
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if strings.Contains(command.String(), "--model haiku") {
			now := atomic.AddInt32(&running, 1)
			for {
				seen := atomic.LoadInt32(&highest)
				if now <= seen || atomic.CompareAndSwapInt32(&highest, seen, now) {
					break
				}
			}
			<-release
			atomic.AddInt32(&running, -1)
			return `{"status": "x", "whose_move": "agent"}`, nil
		}
		return "", nil
	}
	var turns []ChatTurn
	for index := range 5 {
		task, worktree := codeTaskWithMainChat(t, application, false, nil)
		claudetest.Write(t, application.ClaudeProjectsRoot, worktree, firstSessionID,
			claudetest.AgentText("done", testNow.Add(-time.Duration(index+1)*time.Minute), "end_turn"))
		turns = append(turns, ChatTurn{Task: *task, Chat: chatsOf(t, application, task.ID)[0]})
	}
	application.summarizeTurnsInBackground(context.Background(), turns)
	time.Sleep(100 * time.Millisecond)
	close(release)
	application.WaitForSummaries()
	if highest > 2 {
		t.Errorf("%d readings ran at once", highest)
	}
}

func TestNOnASingleChatTaskClearsItsChat(t *testing.T) {
	application := newTestApp(t)
	task, _ := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) { chat.NeedsMe = true })
	if _, err := application.ToggleNeedsMe(task.ID); err != nil {
		t.Fatal(err)
	}
	updated, chats := loadTask(t, application, task.ID), chatsOf(t, application, task.ID)
	if group, _, _ := store.ClassifyWithChats(*updated, chats, testNow, 24*time.Hour); group == store.GroupNeedsYou {
		t.Errorf("still needs you: task %+v, chat %+v", updated, chats[0])
	}
	if _, err := application.ToggleNeedsMe(task.ID); err != nil {
		t.Fatal(err)
	}
	if again := loadTask(t, application, task.ID); !again.NeedsMe {
		t.Error("a second n should flag the task again")
	}
}

func TestUpdateClearsASingleChatsNeed(t *testing.T) {
	application := newTestApp(t)
	passed := testNow.Add(-time.Minute)
	task, _ := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.NeedsMe, chat.CheckBackAt = true, &passed
	})
	checkBack := testNow.Add(2 * time.Hour)
	if _, err := application.LogUpdate(task.ID, UpdateRequest{Text: "waiting on CI", Turn: TurnOthers, CheckBack: &checkBack}); err != nil {
		t.Fatal(err)
	}
	chat := chatsOf(t, application, task.ID)[0]
	if chat.NeedsMe || chat.CheckBackAt != nil {
		t.Errorf("chat = %+v", chat)
	}
	if group, reason, _ := store.ClassifyWithChats(*loadTask(t, application, task.ID), []store.Chat{chat}, testNow, 24*time.Hour); group != store.GroupInProgress {
		t.Errorf("group = %s, reason = %q", group.Title(), reason)
	}
}

func TestParallelNewChatsGetTheirOwnIDs(t *testing.T) {
	application, task, caller, _ := flowFixture(t, store.SurfaceTmux, false)
	previous := fakeRunnerOf(application).Respond
	var mutex sync.Mutex
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "git" && strings.Contains(command.String(), "worktree add") {
			time.Sleep(50 * time.Millisecond)
		}
		mutex.Lock()
		defer mutex.Unlock()
		return previous(command)
	}
	var group sync.WaitGroup
	for _, name := range []string{"api fix", "backfill"} {
		group.Add(1)
		go func(name string) {
			defer group.Done()
			if _, _, err := application.NewChat(context.Background(), NewChatRequest{Caller: caller, Name: name, Brief: "Goal: " + name}); err != nil {
				t.Error(err)
			}
		}(name)
	}
	group.Wait()
	chats := chatsOf(t, application, task.ID)
	names := map[string]string{}
	for _, chat := range chats {
		names[chat.ID] = chat.Name
	}
	if len(chats) != 3 || len(names) != 3 {
		t.Errorf("chats = %+v", chats)
	}
}

func TestSyncDoesNotResurrectARetiredChat(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithMainChat(t, application, false, nil)
	putChat(t, application, task.ID, store.Chat{ID: "c2", Name: "api fix", SessionID: secondSessionID, Directory: worktree,
		Surface: store.SurfaceTmux, LastActivity: testNow.Add(-time.Hour)})
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "33333333-3333-4333-8333-333333333333",
		claudetest.UserPrompt("new agent", testNow.Add(-time.Minute)))
	var retire sync.Once
	retiredDuringSync := make(chan struct{})
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "ps" {
			retire.Do(func() {
				go func() {
					defer close(retiredDuringSync)
					if err := application.Store.UpdateChats(task.ID, func(chats []store.Chat) ([]store.Chat, error) {
						for index := range chats {
							if chats[index].ID == "c2" {
								chats[index].Retired = true
							}
						}
						return chats, nil
					}); err != nil {
						t.Error(err)
					}
				}()
				time.Sleep(50 * time.Millisecond)
			})
			return "/x/claude --resume " + firstSessionID + "\n", nil
		}
		return "", nil
	}
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-retiredDuringSync:
	case <-time.After(3 * time.Second):
		t.Fatal("the concurrent retire never finished")
	}
	if chat := chatNamed(t, application, task.ID, "c2"); !chat.Retired {
		t.Errorf("a chat retired during the sync came back: %+v", chat)
	}
}

func TestOrcaWriteBackKeepsAnUpdateMadeMeanwhile(t *testing.T) {
	application := newTestApp(t)
	task, _ := orcaTaskForWriteBack(t, application, nil)
	previous := fakeRunnerOf(application).Respond
	updated := false
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "orca" && strings.Contains(command.String(), "--comment") && !updated {
			updated = true
			if _, err := application.LogUpdate(task.ID, UpdateRequest{Text: "my own words", Turn: TurnOthers}); err != nil {
				t.Error(err)
			}
		}
		return previous(command)
	}
	refreshAndWait(t, application)
	if !updated {
		t.Fatal("no comment was written")
	}
	if reloaded := loadTask(t, application, task.ID); reloaded.StatusLine != "my own words" {
		t.Errorf("the update was overwritten: %+v", reloaded)
	}
}

func TestHungStateSourcesTimeOut(t *testing.T) {
	application := newTestApp(t)
	stateSourceTimeout = 50 * time.Millisecond
	defer func() { stateSourceTimeout = defaultStateSourceTimeout }()
	codeTaskWithMainChat(t, application, false, nil)
	fakeRunnerOf(application).RespondContext = func(ctx context.Context, command runner.Command) (string, error) {
		if len(command.Arguments) > 0 && (command.Arguments[0] == "agents" || command.Arguments[0] == "status" || command.Arguments[0] == "worktree") {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "", nil
	}
	finished := make(chan struct{})
	go func() {
		_, _ = application.RefreshHome(context.Background())
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("a hung claude or orca froze the refresh")
	}
}

func TestRefreshIsSingleFlight(t *testing.T) {
	application := newTestApp(t)
	codeTaskWithMainChat(t, application, false, nil)
	block := make(chan struct{})
	var agentCalls int32
	fakeRunnerOf(application).RespondContext = func(ctx context.Context, command runner.Command) (string, error) {
		if len(command.Arguments) > 0 && command.Arguments[0] == "agents" {
			atomic.AddInt32(&agentCalls, 1)
			<-block
		}
		return "[]", nil
	}
	first := make(chan struct{})
	go func() {
		_, _ = application.RefreshHome(context.Background())
		close(first)
	}()
	defer func() { <-first }()
	for atomic.LoadInt32(&agentCalls) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	second := make(chan struct{})
	go func() {
		_, _ = application.RefreshHome(context.Background())
		close(second)
	}()
	select {
	case <-second:
	case <-time.After(time.Second):
		t.Error("a second refresh waited on the first instead of showing the board")
	}
	calls := atomic.LoadInt32(&agentCalls)
	close(block)
	if calls != 1 {
		t.Errorf("a second refresh synced while the first was running (%d calls)", calls)
	}
}

func TestHandoffLeavesTerminalsAloneUnlessAsked(t *testing.T) {
	application, task, caller, _ := flowFixture(t, store.SurfaceTmux, false)
	server := newFakeTmuxServer()
	server.sessionExists = true
	server.windows[task.ID] = "@3"
	previous := fakeRunnerOf(application).Respond
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "tmux" {
			return server.respond(command)
		}
		return previous(command)
	}
	if _, _, err := application.Handoff(context.Background(), HandoffRequest{Caller: caller, Brief: "Goal: x"}); err != nil {
		t.Fatal(err)
	}
	for _, line := range fakeRunnerOf(application).CommandLines() {
		if strings.Contains(line, "kill-window") || strings.Contains(line, "terminal close") {
			t.Errorf("a terminal was closed without being asked: %s", line)
		}
	}
}

func TestOrcaCloseUsesOnlyTheKnownTerminal(t *testing.T) {
	application := newTestApp(t)
	answerOrcaAndTmux(application, newFakeTmuxServer(), true,
		`{"ok":true,"result":{"terminals":[{"handle":"term_1","agentIdentity":"claude"}]}}`)
	task, _ := twoChatsOnSurface(t, application, store.SurfaceOrca)
	chat := chatNamed(t, application, task.ID, "c2")
	if err := (orcaSurface{app: application}).Close(context.Background(), *task, chat); err != nil {
		t.Fatal(err)
	}
	if _, closed := fakeRunnerOf(application).Find("orca terminal close"); closed {
		t.Error("closed a terminal taskdeck never opened for this chat")
	}
}

func TestOpeningAnOpenChatKeepsItsSession(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	server.sessionExists = true
	task, _ := codeTaskWithMainChat(t, application, false, nil)
	server.windows[task.ID] = "@4"
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "tmux" && strings.Contains(command.String(), "display-message") {
			return "500\n", nil
		}
		if command.Name == "ps" {
			return "  500     1 /bin/sh\n  501   500 /Users/me/.local/bin/claude\n", nil
		}
		return server.respond(command)
	}
	if _, err := application.OpenChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	if chat := chatsOf(t, application, task.ID)[0]; chat.SessionID != firstSessionID || len(chat.PreviousSessions) != 0 {
		t.Errorf("opening a running chat changed its session: %+v", chat)
	}
}

func TestExplicitTaskWinsOverTheEnvironment(t *testing.T) {
	application := newTestApp(t)
	first := taskWithChats(t, application, "First", store.Chat{ID: "c1", Main: true, Directory: "/a"}, store.Chat{ID: "c2", Directory: "/a2"})
	second := taskWithChats(t, application, "Second", store.Chat{ID: "c1", Main: true, Directory: "/b"})
	caller, err := application.ResolveCaller(first.ID+"/c2", "/", second.ID)
	if err != nil || caller.Task.ID != second.ID || caller.Chat.ID != "c1" {
		t.Errorf("caller = %+v, err = %v", caller, err)
	}
	same, err := application.ResolveCaller(first.ID+"/c2", "/", first.ID)
	if err != nil || same.Chat.ID != "c2" {
		t.Errorf("the environment's chat of the same task should win: %+v, %v", same, err)
	}
}

func TestOrcaChatAlertsWhenOrcaIsDown(t *testing.T) {
	application := newTestApp(t)
	_, sent := twoChatTask(t, application, `{"status": "ready", "next_action": "Release the hold",
		"whose_move": "me", "waiting_on": "", "check_back_minutes": null}`, func(chat *store.Chat) {
		chat.Surface = store.SurfaceOrca
	})
	refreshAndWait(t, application)
	if len(*sent) != 1 {
		t.Errorf("with Orca down nobody alerted: %+v", *sent)
	}
}

func TestHandoffSuggestedForLongOrOldChats(t *testing.T) {
	application := newTestApp(t)
	application.Config.ResumeMaxMessages = 3
	task, worktree := codeTaskWithMainChat(t, application, false, nil)
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, firstSessionID,
		claudetest.UserPrompt("one", testNow), claudetest.UserPrompt("two", testNow), claudetest.UserPrompt("three", testNow))
	if !application.HandoffSuggested(*task, chatsOf(t, application, task.ID)[0]) {
		t.Error("a long chat should suggest a handoff")
	}
	application.Config.ResumeMaxMessages = 200
	if application.HandoffSuggested(*task, chatsOf(t, application, task.ID)[0]) {
		t.Error("a short, recent chat should not")
	}
}

var _ = errors.New

// putChat replaces the task's chat with the same id, or adds it.
func putChat(t *testing.T, application *App, taskID string, chat store.Chat) {
	t.Helper()
	if err := application.Store.UpdateChats(taskID, func(chats []store.Chat) ([]store.Chat, error) {
		for index := range chats {
			if chats[index].ID == chat.ID {
				chats[index] = chat
				return chats, nil
			}
		}
		return append(chats, chat), nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryNeverSearchesAFolderTheChatOnlyStartedIn(t *testing.T) {
	application := newTestApp(t)
	parent := t.TempDir()
	task, _ := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Directory, chat.Branch = parent, ""
	})
	claudetest.Write(t, application.ClaudeProjectsRoot, parent, "44444444-4444-4444-8444-444444444444",
		claudetest.UserPrompt("another task's work", testNow.Add(-time.Minute)))
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if chats := chatsOf(t, application, task.ID); len(chats) != 1 || chats[0].SessionID != firstSessionID ||
		len(chats[0].PreviousSessions) != 0 {
		t.Errorf("a session from a shared parent folder was filed under the task: %+v", chats)
	}
}
