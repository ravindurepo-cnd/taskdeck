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
	"github.com/charmbracelet/x/ansi"

	"taskdeck/internal/app"
	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
	"taskdeck/internal/tmux"
)

var testNow = time.Date(2026, 12, 5, 0, 29, 0, 0, time.FixedZone("IST", 5*3600+1800))

func newTestApplication(t *testing.T, insideWorkspace bool) (*app.App, *runnertest.Fake) {
	t.Helper()
	home := t.TempDir()
	if err := config.Init(home); err != nil {
		t.Fatal(err)
	}
	fake := &runnertest.Fake{Respond: func(command runner.Command) (string, error) {
		switch verb, _ := runnertest.TmuxVerb(command); verb {
		case "has-session":
			return "", errors.New("no server running")
		case "new-session":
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
		Tmux: tmux.Client{Runner: fake, Socket: "taskdeck", Session: "taskdeck",
			Inside: func() bool { return insideWorkspace }},
		LookPath:         func(file string) (string, error) { return "/usr/bin/" + file, nil },
		SpawnBrief:       func(string) error { return nil },
		PrepareWorkspace: func(context.Context) error { return nil },
		Notify:           func(context.Context, app.Notification) error { return nil },
		Now:              func() time.Time { return testNow },
	}, fake
}

// settle runs a command and feeds its message back into the model until nothing is left;
// it never runs the refresh timer, which only Init starts.
func settle(t *testing.T, model Model, command tea.Cmd) Model {
	t.Helper()
	for command != nil {
		message := command()
		if message == nil {
			return model
		}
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
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "ctrl+u":
		return tea.KeyMsg{Type: tea.KeyCtrlU}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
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

// click renders the screen, waits for the zone manager to record positions, then clicks the
// top-left cell of the zone.
func click(t *testing.T, model Model, zoneID string) Model {
	t.Helper()
	model.View()
	deadline := time.Now().Add(2 * time.Second)
	time.Sleep(40 * time.Millisecond)
	for {
		if info := model.zones.Get(zoneID); info != nil && !info.IsZero() {
			mouse := tea.MouseMsg{X: info.StartX, Y: info.StartY, Action: tea.MouseActionPress,
				Button: tea.MouseButtonLeft}
			updated, command := model.Update(mouse)
			return settle(t, updated.(Model), command)
		}
		if time.Now().After(deadline) {
			t.Fatalf("zone %s was never rendered", zoneID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func addTask(t *testing.T, application *app.App, title, kind string) *store.Task {
	t.Helper()
	result, err := application.Add(context.Background(), app.AddRequest{Title: title, Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	return result.Task
}

func openModel(application *app.App) Model {
	model := New(application)
	model.width, model.height = 120, 40
	return model
}

func plainView(model Model) string {
	return ansi.Strip(model.View())
}

func TestViewShowsHeaderGroupsCardAndBroken(t *testing.T) {
	application, _ := newTestApplication(t, false)
	addTask(t, application, "PR 42 comments", store.KindReview)
	brokenFolder := filepath.Join(application.Store.TasksDir(), "20261101-101010.000")
	_ = os.MkdirAll(brokenFolder, 0o755)
	_ = os.WriteFile(filepath.Join(brokenFolder, "task.json"), []byte("{"), 0o644)
	view := plainView(openModel(application))
	for _, expected := range []string{
		"◆ taskdeck", "0 need you", "+ New task", "⌕ Search", "IN PROGRESS · 1", "▌1 REVIEW  PR 42 comments",
		"In progress · updated", "✎ Update", "⚑ Needs me", "⏸ Park", "✓ Done", "BROKEN · 1",
		"! 20261101-101010.000: task.json unreadable", "⏎ open",
	} {
		if !strings.Contains(view, expected) {
			t.Errorf("view lacks %q:\n%s", expected, view)
		}
	}
}

func TestNarrowTerminalStacksCardUnderList(t *testing.T) {
	application, _ := newTestApplication(t, false)
	addTask(t, application, "PR 42 comments", store.KindReview)
	model := openModel(application)
	model.width = 80
	lines := strings.Split(plainView(model), "\n")
	rowLine, cardLine := -1, -1
	for index, line := range lines {
		if strings.Contains(line, "▌1 REVIEW") {
			rowLine = index
		}
		if strings.Contains(line, "In progress · updated") {
			cardLine = index
		}
	}
	if rowLine < 0 || cardLine <= rowLine {
		t.Errorf("card not under the list:\n%s", strings.Join(lines, "\n"))
	}
}

func TestEnterOnNonCodeTaskOpensUpdateAndReRanks(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := addTask(t, application, "Send update to Priya", store.KindEmail)
	model := press(t, openModel(application), key("enter"))
	if model.form == nil || model.form.kind != formUpdate {
		t.Fatal("enter did not open the update dialog")
	}
	model = press(t, model, typed("Priya sent the numbers")...)
	model = press(t, model, key("tab"), key("right"), key("enter"))
	updated, _ := application.Store.Load(task.ID)
	if !updated.NeedsMe || updated.StatusLine != "Priya sent the numbers" {
		t.Errorf("updated = %+v", updated)
	}
	if view := plainView(model); !strings.Contains(view, "NEEDS YOU NOW · 1") ||
		!strings.Contains(view, "updated Send update to Priya; your move") {
		t.Errorf("view:\n%s", view)
	}
}

func TestUpdateNeedsText(t *testing.T) {
	application, _ := newTestApplication(t, false)
	addTask(t, application, "x", store.KindOther)
	model := press(t, openModel(application), key("u"), key("enter"))
	if model.form == nil || model.form.err != "say what happened, or pick one of the quick choices" {
		t.Errorf("form = %+v", model.form)
	}
}

func TestParkDialog(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := addTask(t, application, "Send update", store.KindEmail)
	model := press(t, openModel(application), key("p"))
	model = press(t, model, typed("waiting on numbers")...)
	model = press(t, model, key("tab"))
	model = press(t, model, typed("+2h")...)
	model = press(t, model, key("enter"))
	parked, _ := application.Store.Load(task.ID)
	if !parked.Parked || parked.StatusLine != "waiting on numbers" || parked.WakeAt == nil {
		t.Errorf("parked = %+v", parked)
	}
	if view := plainView(model); !strings.Contains(view, "PARKED · 1") || !strings.Contains(view, "wakes Sat 02:29") {
		t.Errorf("view:\n%s", view)
	}
}

func TestParkDialogRejectsBadWakeAndStaysOpen(t *testing.T) {
	application, _ := newTestApplication(t, false)
	addTask(t, application, "Send update", store.KindEmail)
	model := press(t, openModel(application), key("p"), key("tab"))
	model = press(t, model, typed("someday")...)
	model = press(t, model, key("enter"))
	if model.form == nil || model.form.err == "" {
		t.Fatalf("form = %+v", model.form)
	}
	if !strings.Contains(plainView(model), "! cannot read date") {
		t.Errorf("error not shown:\n%s", plainView(model))
	}
	model = press(t, model, key("esc"))
	if model.form != nil {
		t.Error("esc did not close the dialog")
	}
}

func TestNewTaskDialogWithKeys(t *testing.T) {
	application, _ := newTestApplication(t, false)
	model := press(t, openModel(application), key("a"))
	model = press(t, model, typed("Send update to Priya")...)
	model = press(t, model, key("tab"), key("tab"))
	model = press(t, model, typed("send before 17:00")...)
	model = press(t, model, key("enter"))
	tasks, _, _ := application.Store.List()
	if len(tasks) != 1 || tasks[0].Kind != store.KindOther || tasks[0].NextAction != "send before 17:00" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if !strings.Contains(plainView(model), "▌1 OTHER   Send update to Priya") {
		t.Errorf("new task not selected:\n%s", plainView(model))
	}
}

func TestNewCodeTaskNeedsRepo(t *testing.T) {
	application, _ := newTestApplication(t, false)
	model := press(t, openModel(application), key("a"))
	model = press(t, model, typed("Fix retries")...)
	model.form.focusField("kind")
	model = press(t, model, key("c"), key("enter"))
	if model.form == nil || model.form.err != "a code task needs a repo folder" ||
		model.form.focusedField().key != "repo" {
		t.Errorf("form = %+v", model.form)
	}
}

func TestEditDialogRenames(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := addTask(t, application, "Old title", store.KindOther)
	model := press(t, openModel(application), key("e"), key("ctrl+u"))
	model = press(t, model, typed("New title")...)
	model = press(t, model, key("enter"))
	edited, _ := application.Store.Load(task.ID)
	if edited.Title != "New title" {
		t.Errorf("edited = %+v", edited)
	}
	if !strings.Contains(plainView(model), "saved New title") {
		t.Errorf("view:\n%s", plainView(model))
	}
}

func TestDoneAsksForConfirmation(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := addTask(t, application, "Finish me", store.KindOther)
	model := press(t, openModel(application), key("d"), key("n"))
	if _, err := application.Store.Load(task.ID); err != nil {
		t.Fatal("task archived although the user said no")
	}
	model = press(t, model, key("d"), key("y"))
	if _, err := application.Store.Load(task.ID); err == nil {
		t.Error("task not archived after y")
	}
	if !strings.Contains(plainView(model), "archived Finish me") {
		t.Errorf("view:\n%s", plainView(model))
	}
}

func TestSearchFiltersAndEscClears(t *testing.T) {
	application, _ := newTestApplication(t, false)
	addTask(t, application, "Send update to Priya", store.KindEmail)
	addTask(t, application, "Review PR 42", store.KindReview)
	model := press(t, openModel(application), key("/"))
	model = press(t, model, typed("priya")...)
	if view := plainView(model); strings.Contains(view, "Review PR 42") || !strings.Contains(view, "Send update") {
		t.Errorf("filtered view:\n%s", view)
	}
	model = press(t, model, key("enter"), key("esc"))
	if !strings.Contains(plainView(model), "Review PR 42") {
		t.Errorf("esc did not clear the search:\n%s", plainView(model))
	}
}

func TestClickRowSelectsThenOpens(t *testing.T) {
	application, _ := newTestApplication(t, false)
	first := addTask(t, application, "First task", store.KindOther)
	second := addTask(t, application, "Second task", store.KindOther)
	model := openModel(application)
	target := second
	if model.selectedID == second.ID {
		target = first
	}
	model = click(t, model, "row:"+target.ID)
	if model.selectedID != target.ID || model.form != nil {
		t.Fatalf("first click: selected %s, form %v", model.selectedID, model.form)
	}
	model.lastClickAt = time.Time{}
	model = click(t, model, "row:"+target.ID)
	if model.form == nil || model.form.kind != formUpdate || model.form.targetID != target.ID {
		t.Errorf("clicking the selected row did not open it")
	}
}

func TestClickCardButtonsAndDialogButtons(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := addTask(t, application, "Click me", store.KindEmail)
	model := click(t, openModel(application), "btn:park")
	if model.form == nil || model.form.kind != formPark {
		t.Fatal("Park button did not open the park dialog")
	}
	model = click(t, model, "form:cancel")
	if model.form != nil {
		t.Fatal("Cancel did not close the dialog")
	}
	model = click(t, model, "btn:needs")
	if flagged, _ := application.Store.Load(task.ID); !flagged.NeedsMe {
		t.Error("Needs me button did not flag the task")
	}
	model = click(t, model, "btn:done")
	model = click(t, model, "form:submit")
	if _, err := application.Store.Load(task.ID); err == nil {
		t.Error("Archive button did not archive the task")
	}
}

func TestClickNewTaskAndChips(t *testing.T) {
	application, _ := newTestApplication(t, false)
	model := click(t, openModel(application), "btn:new")
	if model.form == nil || model.form.kind != formNewTask {
		t.Fatal("+ New task did not open the dialog")
	}
	model = click(t, model, "chip:kind:email")
	if model.form.choice("kind") != store.KindEmail {
		t.Errorf("kind = %s", model.form.choice("kind"))
	}
	model = click(t, model, "field:title")
	model = press(t, model, typed("Clicked together")...)
	model = click(t, model, "form:submit")
	tasks, _, _ := application.Store.List()
	if len(tasks) != 1 || tasks[0].Kind != store.KindEmail || tasks[0].Title != "Clicked together" {
		t.Errorf("tasks = %+v", tasks)
	}
}

func TestOpenCodeTaskOutsideWorkspaceQuitsWithAttachCommand(t *testing.T) {
	application, _ := newTestApplication(t, false)
	worktree := t.TempDir()
	task := &store.Task{Title: "Code", Kind: store.KindCode, Worktree: &worktree}
	if err := application.Store.Create(task, testNow); err != nil {
		t.Fatal(err)
	}
	model := press(t, openModel(application), key("enter"))
	if !strings.Contains(model.ExitMessage(), "run: tmux -L taskdeck attach-session -t =taskdeck") {
		t.Errorf("exit message = %q", model.ExitMessage())
	}
}

func TestQLeavesTheWorkspaceWithoutQuitting(t *testing.T) {
	application, fake := newTestApplication(t, true)
	addTask(t, application, "x", store.KindOther)
	press(t, openModel(application), key("q"))
	if _, ok := fake.Find("tmux -L taskdeck detach-client -s =taskdeck"); !ok {
		t.Errorf("q did not detach: %v", fake.CommandLines())
	}
}

func TestUpdateInPlainWords(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := addTask(t, application, "Track 860", store.KindEmail)
	model := press(t, openModel(application), key("u"))
	model = press(t, model, typed("waiting on circle ci, check in 15 mins")...)
	model = press(t, model, key("enter"))
	updated, _ := application.Store.Load(task.ID)
	if updated.NeedsMe || updated.WaitingOn != "circle ci" || updated.WakeAt == nil {
		t.Fatalf("updated = %+v", updated)
	}
	view := plainView(model)
	if !strings.Contains(view, "got it: waiting on circle ci, check back 00:44") || !strings.Contains(view, "back 00:44") {
		t.Errorf("view:\n%s", view)
	}
}

func TestQuickChoiceWaitsFifteenMinutes(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := addTask(t, application, "Quick", store.KindOther)
	model := press(t, openModel(application), key("u"), key("tab"), key("right"), key("right"), key("enter"))
	updated, _ := application.Store.Load(task.ID)
	if updated.NeedsMe || updated.WakeAt == nil || !updated.WakeAt.Equal(testNow.Add(15*time.Minute)) ||
		updated.StatusLine != "Waiting; checking back in 15 minutes" {
		t.Errorf("updated = %+v", updated)
	}
	_ = model
}

func TestNumberKeysPickRowsFromTheTop(t *testing.T) {
	application, _ := newTestApplication(t, false)
	for _, title := range []string{"First", "Second", "Third"} {
		addTask(t, application, title, store.KindOther)
	}
	model := openModel(application)
	model = press(t, model, key("2"))
	if model.cursor != 1 || model.selectedID != model.rows[1].Task.ID {
		t.Errorf("2 picked row %d", model.cursor)
	}
	model = press(t, model, key("9"))
	if model.cursor != 1 {
		t.Errorf("9 with three rows moved the cursor to %d", model.cursor)
	}
	model = press(t, model, key("1"))
	view := plainView(model)
	if model.cursor != 0 || !strings.Contains(view, "▌1 OTHER") || !strings.Contains(view, " 2 OTHER") ||
		!strings.Contains(view, " 3 OTHER") || !strings.Contains(view, "1-9 pick") {
		t.Errorf("cursor %d, view:\n%s", model.cursor, view)
	}
}

func TestSummaryShowsOnlyTheAboutParagraph(t *testing.T) {
	application, _ := newTestApplication(t, false)
	task := addTask(t, application, "Delivery days", store.KindOther)
	brief := "**About:** Delivery days sync drops days for Midwest Imports customers (PSUP-2380).\n\n" +
		"**Done:** rewrote the writers and added tests.\nNext action: open the PR.\n"
	if err := os.WriteFile(application.Store.BriefPath(task.ID), []byte(brief), 0o644); err != nil {
		t.Fatal(err)
	}
	view := plainView(openModel(application))
	if !strings.Contains(view, "Delivery days sync drops days for Midwest") || strings.Contains(view, "About:") ||
		strings.Contains(view, "rewrote the writers") {
		t.Errorf("view:\n%s", view)
	}
}
