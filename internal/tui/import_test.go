package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/app"
	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
)

// newImportApplication is a test app over a real repository with two worktrees, alpha-fix
// and beta-feature; git is real, while claude (for the brief), lsof and tmux are fakes.
func newImportApplication(t *testing.T) (*app.App, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	application, fake := newTestApplication(t, false)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	repo := filepath.Join(base, "project")
	for _, arguments := range [][]string{
		{"init", "-q", repo},
		{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.test", "commit", "-q", "--allow-empty", "-m", "init"},
		{"-C", repo, "worktree", "add", "-q", repo + "-alpha", "-b", "alpha-fix"},
		{"-C", repo, "worktree", "add", "-q", repo + "-beta", "-b", "beta-feature"},
	} {
		if output, err := exec.Command("git", arguments...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", arguments, output)
		}
	}
	tmuxResponse := fake.Respond
	fake.Respond = func(command runner.Command) (string, error) {
		switch command.Name {
		case "git":
			return runner.Exec{}.Run(context.Background(), command)
		case "lsof", "/usr/bin/claude":
			return "", nil
		}
		return tmuxResponse(command)
	}
	return application, repo
}

func titles(application *app.App) []string {
	tasks, _, _ := application.Store.List()
	var names []string
	for _, task := range tasks {
		names = append(names, task.Title)
	}
	return names
}

func TestImportPicksAWorktreeWithKeys(t *testing.T) {
	application, repo := newImportApplication(t)
	_ = config.SaveState(application.Home, config.State{LastRepo: repo})
	model := press(t, openModel(application), key("i"))
	view := plainView(model)
	if !strings.Contains(view, "Import a worktree") || !strings.Contains(view, "alpha-fix") ||
		!strings.Contains(view, "beta-feature") || strings.Contains(view, "▌ project ") {
		t.Fatalf("dialog:\n%s", view)
	}
	model = press(t, model, typed("beta")...)
	if view := plainView(model); strings.Contains(view, "alpha-fix") {
		t.Errorf("search did not filter:\n%s", view)
	}
	model = press(t, model, key("enter"))
	if model.form != nil {
		t.Fatalf("dialog still open: %s", model.form.err)
	}
	if names := titles(application); len(names) != 1 || names[0] != "beta feature" {
		t.Errorf("tasks = %v", names)
	}
	if view := plainView(model); !strings.Contains(view, "imported beta feature") || !strings.Contains(view, "▌1 CODE    beta feature") {
		t.Errorf("view:\n%s", view)
	}
}

func TestImportWithClicks(t *testing.T) {
	application, repo := newImportApplication(t)
	_ = config.SaveState(application.Home, config.State{LastRepo: repo})
	model := click(t, openModel(application), "btn:import")
	model = click(t, model, "item:worktree:1")
	if item, _ := model.form.field("worktree").list.selectedItem(); item.label != "beta-feature" &&
		item.label != "alpha-fix" {
		t.Fatalf("selected = %+v", item)
	}
	chosen, _ := model.form.field("worktree").list.selectedItem()
	model = click(t, model, "form:submit")
	if names := titles(application); len(names) != 1 || names[0] != titleOf(chosen.label) {
		t.Errorf("tasks = %v, chose %s", names, chosen.label)
	}
}

func titleOf(branch string) string {
	return strings.ReplaceAll(branch, "-", " ")
}

func TestImportLooksAgainWhenTheRepoChanges(t *testing.T) {
	application, repo := newImportApplication(t)
	model := press(t, openModel(application), key("i"))
	if !strings.Contains(plainView(model), "Type the repo folder above and press enter.") {
		t.Fatalf("no repo prompt:\n%s", plainView(model))
	}
	model = press(t, model, typed(repo)...)
	model = press(t, model, key("enter"))
	if model.form == nil || len(model.form.field("worktree").list.items) != 2 {
		t.Fatalf("form = %+v", model.form)
	}
	if model.form.focusedField().key != "worktree" {
		t.Error("focus did not move to the list after looking")
	}
}

func TestImportShowsWhenEverythingIsImported(t *testing.T) {
	application, repo := newImportApplication(t)
	for _, suffix := range []string{"-alpha", "-beta"} {
		if _, err := application.Adopt(context.Background(), app.AdoptRequest{Path: repo + suffix}); err != nil {
			t.Fatal(err)
		}
	}
	_ = config.SaveState(application.Home, config.State{LastRepo: repo})
	model := press(t, openModel(application), key("i"))
	if !strings.Contains(plainView(model), "Every worktree here is already a task.") {
		t.Errorf("view:\n%s", plainView(model))
	}
	model = press(t, model, key("enter"))
	if model.form == nil || model.form.err != "pick a worktree from the list" {
		t.Errorf("form = %+v", model.form)
	}
}

func TestImportReportsABadRepo(t *testing.T) {
	application, _ := newImportApplication(t)
	fake := application.Runner.(*runnertest.Fake)
	fake.Respond = func(command runner.Command) (string, error) {
		if command.Name == "git" {
			return "", errors.New("git -C: not a git repository")
		}
		return "", nil
	}
	_ = config.SaveState(application.Home, config.State{LastRepo: "/not/a/repo"})
	model := press(t, openModel(application), key("i"))
	if model.form == nil || !strings.Contains(model.form.err, "not a git repository") {
		t.Errorf("form = %+v", model.form)
	}
}

func TestLinkChatDialog(t *testing.T) {
	application, _ := newTestApplication(t, false)
	worktree := t.TempDir()
	task := &store.Task{Title: "Routes", Kind: store.KindCode, Worktree: &worktree}
	if err := application.Store.Create(task, testNow); err != nil {
		t.Fatal(err)
	}
	transcript := claudetest.Write(t, application.ClaudeProjectsRoot, "/orca/workspace", "orca-chat",
		claudetest.UserPrompt("tests in "+worktree, testNow.Add(-time.Hour)),
		claudetest.AgentText("Release the hold on CircleCI?", testNow.Add(-time.Hour), "end_turn"))
	quiet := time.Now().Add(-10 * time.Minute)
	_ = os.Chtimes(transcript, quiet, quiet)
	model := press(t, openModel(application), key("l"))
	if view := plainView(model); !strings.Contains(view, "Open a chat") || !strings.Contains(view, "★ 1 ·") {
		t.Fatalf("dialog:\n%s", view)
	}
	model = press(t, model, key("enter"))
	links, _ := application.Store.Sessions(task.ID)
	if len(links) != 1 || links[0].SessionID != "orca-chat" {
		t.Errorf("links = %+v", links)
	}
	if picked, _ := application.Store.Load(task.ID); picked.ChatSession != "orca-chat" {
		t.Errorf("chat not picked: %+v", picked)
	}
	if !strings.Contains(model.ExitMessage(), "attach-session") {
		t.Errorf("exit message = %q", model.ExitMessage())
	}
}
