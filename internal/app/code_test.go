package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"Retry logic: investigate!":   "retry-logic-investigate",
		"  PSUP-1986 Dispatch dedup ": "psup-1986-dispatch-dedup",
		"!!!":                         "",
		strings.Repeat("abc ", 20):    "abc-abc-abc-abc-abc-abc-abc-abc-abc-abc",
	}
	for title, expected := range cases {
		if actual := Slug(title); actual != expected {
			t.Errorf("Slug(%q) = %q; want %q", title, actual, expected)
		}
	}
}

func TestNewSessionIDIsUUID(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	first, second := NewSessionID(), NewSessionID()
	if !pattern.MatchString(first) || first == second {
		t.Errorf("session ids %q, %q", first, second)
	}
}

// codeTaskFixture is a test app whose fake git reports repoRoot as the repo's top level.
func codeTaskFixture(t *testing.T) (*App, *fakeTmuxServer, string) {
	t.Helper()
	application := newTestApp(t)
	repoRoot := filepath.Join(t.TempDir(), "project")
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "git" && strings.Contains(command.String(), "rev-parse --show-toplevel") {
			return repoRoot + "\n", nil
		}
		return server.respond(command)
	}
	return application, server, repoRoot
}

func TestAddCodeTaskCreatesWorktreeAndStartsInvestigation(t *testing.T) {
	application, _, repoRoot := codeTaskFixture(t)
	_ = application.SetOrcaChecklistDone()
	result, err := application.Add(context.Background(), AddRequest{
		Title: "Retry logic", Kind: store.KindCode, Repo: "/typed/path",
		Ticket: "PSUP-1: retries fire twice", StartInvestigation: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	worktree := repoRoot + "-retry-logic"
	fake := fakeRunnerOf(application)
	if _, ok := fake.Find("git -C /typed/path rev-parse --show-toplevel"); !ok {
		t.Error("repo not resolved")
	}
	if _, ok := fake.Find("git -C " + repoRoot + " worktree add " + worktree + " -b retry-logic"); !ok {
		t.Errorf("worktree not added; commands:\n%s", strings.Join(fake.CommandLines(), "\n"))
	}
	task := loadTask(t, application, result.Task.ID)
	if task.Kind != store.KindCode || task.Worktree == nil || *task.Worktree != worktree ||
		task.Repo == nil || *task.Repo != repoRoot || task.StatusLine != "investigating the ticket" {
		t.Errorf("task = %+v", task)
	}
	window, ok := fake.Find("tmux -L taskdeck new-session")
	if !ok || valueAfter(window.Arguments, "-c") != worktree {
		t.Fatalf("window = %v", window)
	}
	command := window.Arguments[len(window.Arguments)-11:]
	if command[0] != "/bin/sh" || command[4] != "env" || command[5] != "TASKDECK_CHAT="+result.Task.ID+"/c1" ||
		command[6] != "/usr/local/bin/claude" || command[7] != "--session-id" {
		t.Errorf("window command = %q", window.Arguments)
	}
	lastArguments := window.Arguments[len(window.Arguments)-2:]
	if lastArguments[0] != "--" || !strings.Contains(lastArguments[1], "PSUP-1: retries fire twice") ||
		!strings.Contains(lastArguments[1], "Do not change code until I confirm") {
		t.Errorf("prompt arguments = %q", lastArguments)
	}
	if _, ok := fake.Find("tmux -L taskdeck select-window"); !ok {
		t.Error("new window not shown")
	}
	if config.LoadState(application.Home).LastRepo != repoRoot ||
		application.RememberedRepo() != repoRoot {
		t.Error("repo not remembered")
	}
	if !config.LoadState(application.Home).OrcaChecklistDone {
		t.Error("remembering the repo wiped the rest of the saved state")
	}
	if !strings.Contains(result.Message, "run: tmux -L taskdeck attach-session -t =taskdeck") {
		t.Errorf("message = %q", result.Message)
	}
}

func TestAddCodeTaskWaitingForInstruction(t *testing.T) {
	application, _, _ := codeTaskFixture(t)
	_, err := application.Add(context.Background(), AddRequest{
		Title: "Quiet start", Kind: store.KindCode, Repo: "/typed/path",
	})
	if err != nil {
		t.Fatal(err)
	}
	window, _ := fakeRunnerOf(application).Find("tmux -L taskdeck new-session")
	if strings.Contains(strings.Join(window.Arguments, " "), " -- ") ||
		window.Arguments[len(window.Arguments)-2] != "--session-id" {
		t.Errorf("window command = %q", window.Arguments)
	}
}

func TestAddCodeTaskNeedsRepo(t *testing.T) {
	application := newTestApp(t)
	_, err := application.Add(context.Background(), AddRequest{Title: "x", Kind: store.KindCode})
	if err == nil || !strings.Contains(err.Error(), "needs a repo") {
		t.Errorf("err = %v", err)
	}
}

func TestAddCodeTaskRefusesExistingWorktree(t *testing.T) {
	application, _, repoRoot := codeTaskFixture(t)
	if err := os.MkdirAll(repoRoot+"-taken", 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := application.Add(context.Background(), AddRequest{Title: "Taken", Kind: store.KindCode,
		Repo: "/typed/path"})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("err = %v", err)
	}
	if _, ok := fakeRunnerOf(application).Find("git -C " + repoRoot + " worktree add"); ok {
		t.Error("worktree add ran anyway")
	}
}

func TestAddCodeTaskReportsAgentFailureButKeepsTask(t *testing.T) {
	application, server, _ := codeTaskFixture(t)
	server.failNewWindow = true
	result, err := application.Add(context.Background(), AddRequest{Title: "No tmux",
		Kind: store.KindCode, Repo: "/typed/path"})
	if err == nil || !strings.Contains(err.Error(), "is ready, but the agent did not start") ||
		result.Task == nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if _, loadErr := application.Store.Load(result.Task.ID); loadErr != nil {
		t.Error("task not kept")
	}
}

func TestAddCodeTaskGitFailure(t *testing.T) {
	application := newTestApp(t)
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		return "", errors.New("git rev-parse: not a git repository")
	}
	_, err := application.Add(context.Background(), AddRequest{Title: "x", Kind: store.KindCode,
		Repo: "/not/a/repo"})
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("err = %v", err)
	}
	if tasks, _, _ := application.Store.List(); len(tasks) != 0 {
		t.Error("task created although git failed")
	}
}

func TestInvestigationPromptWithoutPlaceholder(t *testing.T) {
	application := newTestApp(t)
	custom := filepath.Join(application.Home, "prompts", "investigate.md")
	if err := os.WriteFile(custom, []byte("Plan it.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if prompt := application.investigationPrompt("TICKET"); prompt != "Plan it.\n\nTICKET\n" {
		t.Errorf("prompt = %q", prompt)
	}
}
