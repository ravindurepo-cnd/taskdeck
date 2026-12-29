package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"taskdeck/internal/app"
	"taskdeck/internal/orca"
	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
)

// orcaHomeApplication is the home running inside Orca, whose only worktree is loose (no task).
func orcaHomeApplication(t *testing.T, loose string) (*app.App, *runnertest.Fake) {
	t.Helper()
	application, fake := newTestApplication(t, false)
	application.Here = store.SurfaceOrca
	application.Orca = orca.Client{Runner: fake, Path: "orca"}
	base := fake.Respond
	fake.Respond = func(command runner.Command) (string, error) {
		if command.Name != "orca" {
			return base(command)
		}
		switch strings.Join(command.Arguments[:2], " ") {
		case "status --json":
			return `{"ok":true,"result":{"runtime":{"reachable":true}}}`, nil
		case "worktree ps":
			return `{"ok":true,"result":{"worktrees":[{"worktreeId":"r::` + loose + `","path":"` + loose + `","displayName":"old experiment"}]}}`, nil
		case "repo list":
			return `{"ok":true,"result":{"repos":[]}}`, nil
		case "agent list":
			return `{"ok":true,"result":{"agents":[]}}`, nil
		}
		return `{"ok":true,"result":{}}`, nil
	}
	return application, fake
}

func startedModel(t *testing.T, application *app.App) Model {
	t.Helper()
	model := openModel(application)
	model = settle(t, model, model.syncAndLoadBoard())
	return settle(t, model, model.firstOrcaChecklist())
}

func TestChecklistShowsOnceOnTheFirstOrcaHome(t *testing.T) {
	loose := t.TempDir()
	application, fake := orcaHomeApplication(t, loose)
	model := startedModel(t, application)
	if view := plainView(model); !strings.Contains(view, "old experiment") || !strings.Contains(view, "Bring in") {
		t.Fatalf("view:\n%s", view)
	}
	press(t, model, key("right"), key("right"), key("enter"))
	if removed, found := fake.Find("orca worktree rm"); !found || !strings.Contains(removed.String(), "path:"+loose) {
		t.Errorf("commands = %v", fake.CommandLines())
	}
	if view := plainView(startedModel(t, application)); strings.Contains(view, "Bring in") {
		t.Errorf("the checklist showed twice:\n%s", view)
	}
}

func TestHeaderCountsWorktreesNotInTaskdeck(t *testing.T) {
	application, _ := orcaHomeApplication(t, t.TempDir())
	_ = application.SetOrcaChecklistDone()
	if view := plainView(startedModel(t, application)); !strings.Contains(view, "1 not in taskdeck") {
		t.Errorf("view:\n%s", view)
	}
}

func TestXAsksBeforeDeleting(t *testing.T) {
	application, fake := orcaHomeApplication(t, t.TempDir())
	_ = application.SetOrcaChecklistDone()
	folder := t.TempDir()
	if err := application.Store.Create(&store.Task{Title: "Old spike", Kind: store.KindCode, Worktree: &folder, InOrca: true}, testNow); err != nil {
		t.Fatal(err)
	}
	model := press(t, startedModel(t, application), key("1"), key("X"))
	if view := plainView(model); !strings.Contains(view, "Delete “Old spike”?") {
		t.Fatalf("view:\n%s", view)
	}
	if _, removed := fake.Find("orca worktree rm"); removed {
		t.Fatal("deleted before confirming")
	}
	press(t, model, key("enter"))
	if removed, found := fake.Find("orca worktree rm"); !found || !strings.Contains(removed.String(), "--force") {
		t.Errorf("commands = %v", fake.CommandLines())
	}
}

func TestQKeepsTheOrcaHomeOpen(t *testing.T) {
	application, _ := orcaHomeApplication(t, t.TempDir())
	_ = application.SetOrcaChecklistDone()
	model := startedModel(t, application)
	updated, command := model.Update(key("q"))
	if command != nil {
		if _, quit := command().(tea.QuitMsg); quit {
			t.Fatal("q closed the home in Orca")
		}
	}
	if view := plainView(updated.(Model)); !strings.Contains(view, "⌘⇧H") {
		t.Errorf("view:\n%s", view)
	}
}
