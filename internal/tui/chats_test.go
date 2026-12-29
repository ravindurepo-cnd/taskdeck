package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/app"
	"taskdeck/internal/claude"
	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/store"
)

const (
	mainSessionID     = "11111111-1111-4111-8111-111111111111"
	apiFixSessionID   = "22222222-2222-4222-8222-222222222222"
	backfillSessionID = "33333333-3333-4333-8333-333333333333"
	docsSessionID     = "44444444-4444-4444-8444-444444444444"
)

// taskWithFourChats is a code task whose "api fix" chat is your move and "backfill" chat is
// blocked, so both get rows under the task; "main" and "docs" are quiet.
func taskWithFourChats(t *testing.T, application *app.App) *store.Task {
	t.Helper()
	worktree := t.TempDir()
	task := &store.Task{Title: "Delivery day", Kind: store.KindCode, Worktree: &worktree}
	if err := application.Store.Create(task, testNow); err != nil {
		t.Fatal(err)
	}
	apiFolder := t.TempDir()
	chats := []store.Chat{
		{ID: "c1", Name: "main", Main: true, Agent: store.AgentClaude, SessionID: mainSessionID, Directory: worktree,
			Surface: store.SurfaceTmux, StatusLine: "Planning the split", LastActivity: testNow.Add(-time.Hour)},
		{ID: "c2", Name: "api fix", Agent: store.AgentClaude, SessionID: apiFixSessionID, Directory: apiFolder,
			Surface: store.SurfaceTmux, NeedsMe: true, NextAction: "Run the one-off on UAT", LastActivity: testNow.Add(-2 * time.Minute)},
		{ID: "c3", Name: "backfill", Agent: store.AgentClaude, SessionID: backfillSessionID, Directory: t.TempDir(),
			Surface: store.SurfaceTmux, State: store.ChatBlocked, StatusLine: "Asks which DPs", LastActivity: testNow.Add(-time.Minute)},
		{ID: "c4", Name: "docs", Agent: store.AgentClaude, SessionID: docsSessionID, Directory: t.TempDir(),
			Surface: store.SurfaceTmux, LastActivity: testNow.Add(-3 * time.Hour)},
		{ID: "c5", Name: "old main", Agent: store.AgentClaude, SessionID: "55555555-5555-4555-8555-555555555555",
			Directory: worktree, Surface: store.SurfaceTmux, Retired: true},
	}
	if err := application.Store.SaveChats(task.ID, chats); err != nil {
		t.Fatal(err)
	}
	return task
}

func chatOfTask(t *testing.T, application *app.App, taskID, chatID string) store.Chat {
	t.Helper()
	chats, err := application.Store.LoadChats(taskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, chat := range chats {
		if chat.ID == chatID {
			return chat
		}
	}
	t.Fatalf("no chat %s in %+v", chatID, chats)
	return store.Chat{}
}

func TestChatRowsFollowTheirTask(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	model := openModel(application)
	if len(model.rows) != 3 || model.rows[0].Chat != nil || model.rows[1].Chat == nil || model.rows[1].Chat.Chat.ID != "c3" ||
		model.rows[2].Chat.Chat.ID != "c2" || model.rows[2].Ranked.Task.ID != task.ID {
		t.Fatalf("rows = %+v", model.rows)
	}
	view := plainView(model)
	if !strings.Contains(view, "└ api fix") || !strings.Contains(view, "└ backfill") || !strings.Contains(view, "2 of 4 chats need you") {
		t.Errorf("view:\n%s", view)
	}
}

func TestNumberKeysReachChatRows(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	model := press(t, openModel(application), key("2"))
	if model.selectedID != task.ID+"/c3" {
		t.Errorf("selected = %q", model.selectedID)
	}
}

func TestEnterOnChatRowOpensThatChat(t *testing.T) {
	application, fake := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	apiFix := chatOfTask(t, application, task.ID, "c2")
	claudetest.Write(t, application.ClaudeProjectsRoot, apiFix.Directory, apiFixSessionID,
		claudetest.UserPrompt("go", testNow.Add(-time.Hour)))
	ageTranscriptFile(t, application.ClaudeProjectsRoot, apiFix.Directory, apiFixSessionID)
	model := press(t, openModel(application), key("3"), key("enter"))
	_ = model
	window, opened := fake.Find("tmux -L taskdeck new-session")
	if !opened || !strings.HasSuffix(window.String(), "--resume "+apiFixSessionID) {
		t.Errorf("commands = %v", fake.CommandLines())
	}
}

func TestNOnChatRowTogglesTheChat(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	press(t, openModel(application), key("3"), key("n"))
	if chat := chatOfTask(t, application, task.ID, "c2"); chat.NeedsMe {
		t.Errorf("chat = %+v", chat)
	}
	if reloaded, _ := application.Store.Load(task.ID); reloaded.NeedsMe {
		t.Errorf("the task's own flag changed: %+v", reloaded)
	}
}

func TestXAsksBeforeRetiring(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	model := press(t, openModel(application), key("2"), key("x"))
	if model.form == nil || model.form.kind != formRetireChat {
		t.Fatalf("form = %+v", model.form)
	}
	if chat := chatOfTask(t, application, task.ID, "c3"); chat.Retired {
		t.Fatal("retired before the confirm")
	}
	press(t, model, key("enter"))
	if chat := chatOfTask(t, application, task.ID, "c3"); !chat.Retired {
		t.Errorf("chat = %+v", chat)
	}
}

func TestNewChatDialogNeedsANameAndBrief(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	model := press(t, openModel(application), key("s"))
	if model.form == nil || model.form.kind != formNewChat {
		t.Fatalf("form = %+v", model.form)
	}
	model = press(t, model, key("enter"))
	if model.form == nil || model.form.err == "" {
		t.Fatalf("an empty dialog was accepted: %+v", model.form)
	}
	model.form.field("name").editor = newLineEditor("reviewer", "")
	model.form.field("brief").editor = newLineEditor("Goal: review the api fix", "")
	model.form.field("where").chosen = 1
	press(t, model, key("enter"))
	chats, _ := application.Store.LoadChats(task.ID)
	last := chats[len(chats)-1]
	if last.Name != "reviewer" || last.ParentChat != "c1" {
		t.Errorf("chats = %+v", chats)
	}
}

func TestCardListsChats(t *testing.T) {
	application, _ := newTestApplication(t, false)
	taskWithFourChats(t, application)
	view := plainView(openModel(application))
	if !strings.Contains(view, "Chats") || !strings.Contains(view, "main") || !strings.Contains(view, "docs") ||
		!strings.Contains(view, "+ 1 retired") {
		t.Errorf("view:\n%s", view)
	}
}

func TestVShowsRetiredChats(t *testing.T) {
	application, _ := newTestApplication(t, false)
	taskWithFourChats(t, application)
	model := openModel(application)
	if strings.Contains(plainView(model), "old main") {
		t.Fatal("a retired chat is shown before v")
	}
	if model = press(t, model, key("v")); !strings.Contains(plainView(model), "old main") {
		t.Errorf("view:\n%s", plainView(model))
	}
}

// ageTranscriptFile makes a transcript look untouched for ten minutes, so the chat does not
// count as open somewhere else.
func ageTranscriptFile(t *testing.T, root, directory, sessionID string) {
	t.Helper()
	path, found := claude.TranscriptPath(root, directory, sessionID)
	if !found {
		t.Fatal("no transcript")
	}
	old := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestCardSaysWhyChatsNeedYou(t *testing.T) {
	application, _ := newTestApplication(t, false)
	taskWithFourChats(t, application)
	model := openModel(application)
	model.width, model.height = 150, 30
	view := plainView(model)
	if !strings.Contains(view, "Your move · 2 of 4 chats need you") || !strings.Contains(view, "Chats") {
		t.Errorf("view:\n%s", view)
	}
}

func TestCardSuggestsAHandoffForALongChat(t *testing.T) {
	application, _ := newTestApplication(t, false)
	worktree := t.TempDir()
	task := &store.Task{Title: "Long chat", Kind: store.KindCode, Worktree: &worktree}
	if err := application.Store.Create(task, testNow); err != nil {
		t.Fatal(err)
	}
	_ = application.Store.SaveChats(task.ID, []store.Chat{{ID: "c1", Name: "main", Main: true, Agent: store.AgentClaude,
		SessionID: mainSessionID, Directory: worktree, Surface: store.SurfaceTmux}})
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, mainSessionID,
		claudetest.UserPrompt("one", testNow), claudetest.UserPrompt("two", testNow), claudetest.UserPrompt("three", testNow))
	application.Config.ResumeMaxMessages = 200
	if strings.Contains(plainView(openModel(application)), "Handoff (suggested)") {
		t.Fatal("a short chat should not suggest a handoff")
	}
	application.Config.ResumeMaxMessages = 3
	if view := plainView(openModel(application)); !strings.Contains(view, "Handoff (suggested)") {
		t.Errorf("view:\n%s", view)
	}
}

func TestMMovesTheChatHere(t *testing.T) {
	application, fake := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	apiFix := chatOfTask(t, application, task.ID, "c2")
	claudetest.Write(t, application.ClaudeProjectsRoot, apiFix.Directory, apiFixSessionID,
		claudetest.UserPrompt("go", testNow.Add(-time.Hour)))
	ageTranscriptFile(t, application.ClaudeProjectsRoot, apiFix.Directory, apiFixSessionID)
	model := press(t, openModel(application), key("3"))
	if !strings.Contains(plainView(model), "m move here") {
		t.Errorf("footer:\n%s", plainView(model))
	}
	press(t, model, key("m"))
	if window, opened := fake.Find("tmux -L taskdeck new-session"); !opened || !strings.HasSuffix(window.String(), "--resume "+apiFixSessionID) {
		t.Errorf("commands = %v", fake.CommandLines())
	}
}

func TestSecondMWaitsForTheFirst(t *testing.T) {
	application, _ := newTestApplication(t, false)
	taskWithFourChats(t, application)
	model := press(t, openModel(application), key("3"))
	updated, first := model.Update(key("m"))
	if first == nil {
		t.Fatal("m did nothing")
	}
	if _, second := updated.(Model).Update(key("m")); second != nil {
		t.Error("a second m started while the first was still running")
	}
	if _, enter := updated.(Model).Update(key("enter")); enter != nil {
		t.Error("Enter started the chat while it was being moved")
	}
}

func TestWOpensAWalkthroughWindow(t *testing.T) {
	application, fake := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	model := press(t, openModel(application), key("3"))
	if !strings.Contains(plainView(model), "w walk through") {
		t.Errorf("footer:\n%s", plainView(model))
	}
	press(t, model, key("w"))
	window, opened := fake.Find("tmux -L taskdeck new-")
	if !opened || !strings.Contains(window.String(), "walk --task "+task.ID+" --chat c2") {
		t.Errorf("commands = %v", fake.CommandLines())
	}
}

func TestTheCardSaysHowFarTheWalkthroughGot(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := taskWithFourChats(t, application)
	model := press(t, openModel(application), key("3"))
	if !strings.Contains(plainView(model), "Walkthrough: not started") {
		t.Errorf("card:\n%s", plainView(model))
	}
	saveFile := filepath.Join(application.Home, "walkthroughs", task.ID, "c2.json")
	_ = os.MkdirAll(filepath.Dir(saveFile), 0o755)
	_ = os.WriteFile(saveFile, []byte(`{"version":1,"explained":7,"updated":"2026-12-29T10:30:00Z"}`), 0o644)
	if view := plainView(press(t, openModel(application), key("3"))); !strings.Contains(view, "Walkthrough: 7 parts explained") {
		t.Errorf("card:\n%s", view)
	}
}
