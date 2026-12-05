package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"taskdeck/internal/app"
	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
	"taskdeck/internal/tmux"
)

var testNow = time.Date(2026, 12, 5, 0, 29, 0, 0, time.FixedZone("IST", 5*3600+1800))

func newTestApplication(t *testing.T) *app.App {
	t.Helper()
	home := t.TempDir()
	if err := config.Init(home); err != nil {
		t.Fatal(err)
	}
	fake := &runnertest.Fake{Respond: func(command runner.Command) (string, error) {
		switch {
		case strings.HasPrefix(command.String(), "tmux has-session"):
			return "", errors.New("no server running")
		case strings.HasPrefix(command.String(), "tmux new-session"):
			return "@1\n", nil
		}
		return "", nil
	}}
	return &app.App{
		Home:               home,
		Config:             config.Defaults(),
		Store:              store.New(home),
		ClaudeProjectsRoot: t.TempDir(),
		Runner:             fake,
		Tmux:               tmux.Client{Runner: fake, Session: "taskdeck", Inside: func() bool { return false }},
		LookPath:           func(file string) (string, error) { return "/usr/bin/" + file, nil },
		SpawnBrief:         func(string) error { return nil },
		PrepareWorkspace:   func(context.Context) error { return nil },
		Now:                func() time.Time { return testNow },
	}
}

// settle runs a command and feeds its message back into the model until nothing is left;
// it never runs the 30-second refresh timer, which tests start by loading the board directly.
func settle(t *testing.T, model Model, command tea.Cmd) Model {
	t.Helper()
	for command != nil {
		message := command()
		if _, quit := message.(tea.QuitMsg); quit {
			return model
		}
		var updated tea.Model
		updated, command = model.Update(message)
		model = updated.(Model)
	}
	return model
}

func press(t *testing.T, model Model, keys ...tea.KeyMsg) Model {
	t.Helper()
	for _, key := range keys {
		updated, command := model.Update(key)
		model = settle(t, updated.(Model), command)
	}
	return model
}

func key(name string) tea.KeyMsg {
	switch name {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

func typed(text string) []tea.KeyMsg {
	var keys []tea.KeyMsg
	for _, character := range text {
		if character == ' ' {
			keys = append(keys, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
			continue
		}
		keys = append(keys, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{character}})
	}
	return keys
}

func openModel(t *testing.T, application *app.App) Model {
	t.Helper()
	model := New(application)
	return settle(t, model, model.loadBoard())
}

func addTask(t *testing.T, application *app.App, title, kind string) *store.Task {
	t.Helper()
	result, err := application.Add(context.Background(), app.AddRequest{Title: title, Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	return result.Task
}

func TestViewShowsGroupsAndBroken(t *testing.T) {
	application := newTestApplication(t)
	addTask(t, application, "PR 42 comments", store.KindReview)
	brokenFolder := filepath.Join(application.Store.TasksDir(), "20261101-101010.000")
	_ = os.MkdirAll(brokenFolder, 0o755)
	_ = os.WriteFile(filepath.Join(brokenFolder, "task.json"), []byte("{"), 0o644)
	view := openModel(t, application).View()
	for _, expected := range []string{
		headerLine, "IN PROGRESS", "> [review] PR 42 comments", "BROKEN",
		"! 20261101-101010.000: task.json unreadable",
	} {
		if !strings.Contains(view, expected) {
			t.Errorf("view lacks %q:\n%s", expected, view)
		}
	}
}

func TestParkFromKeys(t *testing.T) {
	application := newTestApplication(t)
	task := addTask(t, application, "Send update", store.KindEmail)
	model := openModel(t, application)
	model = press(t, model, key("p"))
	if !strings.Contains(model.View(), app.ParkPromptLabel) {
		t.Fatalf("park prompt not shown:\n%s", model.View())
	}
	model = press(t, model, typed("waiting on numbers | +2h")...)
	model = press(t, model, key("enter"))
	parked, _ := application.Store.Load(task.ID)
	if !parked.Parked || parked.StatusLine != "waiting on numbers" || parked.WakeAt == nil {
		t.Errorf("parked = %+v", parked)
	}
	if view := model.View(); !strings.Contains(view, "PARKED") || !strings.Contains(view, "wakes Sat 02:29") {
		t.Errorf("view:\n%s", view)
	}
}

func TestParkPromptRejectsBadWakeAndStaysOpen(t *testing.T) {
	application := newTestApplication(t)
	addTask(t, application, "Send update", store.KindEmail)
	model := press(t, openModel(t, application), key("p"))
	model = press(t, model, typed("x | someday")...)
	model = press(t, model, key("enter"))
	if model.mode != modePark || !strings.Contains(model.message, "error:") {
		t.Errorf("mode = %v, message = %q", model.mode, model.message)
	}
	model = press(t, model, key("esc"))
	if model.mode != modeList {
		t.Error("esc did not close the prompt")
	}
}

func TestAddFromKeys(t *testing.T) {
	application := newTestApplication(t)
	model := openModel(t, application)
	model = press(t, model, key("a"), key("e"))
	model = press(t, model, typed("Send update to Priya")...)
	model = press(t, model, key("enter"))
	model = press(t, model, typed("https://ticket.test/1")...)
	model = press(t, model, key("enter"))
	model = press(t, model, typed("send before 17:00")...)
	model = press(t, model, key("enter"))
	tasks, _, _ := application.Store.List()
	if len(tasks) != 1 || tasks[0].Kind != store.KindEmail || tasks[0].NextAction != "send before 17:00" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if !strings.Contains(model.View(), "> [email]  Send update to Priya") {
		t.Errorf("new task not selected:\n%s", model.View())
	}
}

func TestSearchFiltersAndEscClears(t *testing.T) {
	application := newTestApplication(t)
	addTask(t, application, "Send update to Priya", store.KindEmail)
	addTask(t, application, "Review PR 42", store.KindReview)
	model := press(t, openModel(t, application), key("/"))
	model = press(t, model, typed("priya")...)
	if view := model.View(); strings.Contains(view, "Review PR 42") || !strings.Contains(view, "Send update") {
		t.Errorf("filtered view:\n%s", view)
	}
	model = press(t, model, key("enter"), key("esc"))
	if !strings.Contains(model.View(), "Review PR 42") {
		t.Errorf("esc did not clear the search:\n%s", model.View())
	}
}

func TestDoneAsksForConfirmation(t *testing.T) {
	application := newTestApplication(t)
	task := addTask(t, application, "Finish me", store.KindOther)
	model := press(t, openModel(t, application), key("d"), key("n"))
	if _, err := application.Store.Load(task.ID); err != nil {
		t.Fatal("task archived although the user said no")
	}
	model = press(t, model, key("d"), key("y"))
	if _, err := application.Store.Load(task.ID); err == nil {
		t.Error("task not archived after y")
	}
	if !strings.Contains(model.View(), "archived Finish me") {
		t.Errorf("view:\n%s", model.View())
	}
}

func TestResumeOutsideTmuxQuitsWithAttachCommand(t *testing.T) {
	application := newTestApplication(t)
	addTask(t, application, "Send update", store.KindEmail)
	model := press(t, openModel(t, application), key("enter"))
	if !strings.Contains(model.ExitMessage(), "run: tmux attach-session -t =taskdeck") {
		t.Errorf("exit message = %q", model.ExitMessage())
	}
}
