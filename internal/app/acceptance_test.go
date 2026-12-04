package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// The tests in this file are the v1 acceptance checks of the spec, section 13. The ranking
// checks are in internal/store/store_test.go.

func groupOf(t *testing.T, board Board, id string) store.Group {
	t.Helper()
	for _, section := range board.Sections {
		for _, ranked := range section.Tasks {
			if ranked.Task.ID == id {
				return section.Group
			}
		}
	}
	t.Fatalf("task %s not on the board", id)
	return 0
}

func TestAcceptanceAddParkWakeMovesToNeedsYou(t *testing.T) {
	application := newTestApp(t)
	result, err := application.Add(context.Background(), AddRequest{Title: "Send update", Kind: store.KindEmail})
	if err != nil {
		t.Fatal(err)
	}
	request, err := ParseParkLine("waiting on numbers | 12/10/26 09:00", testNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := application.Park(result.Task.ID, request); err != nil {
		t.Fatal(err)
	}
	board, _ := application.LoadBoard()
	if groupOf(t, board, result.Task.ID) != store.GroupParked {
		t.Error("parked task not in PARKED")
	}
	application.Now = func() time.Time { return *request.WakeAt }
	board, _ = application.LoadBoard()
	if groupOf(t, board, result.Task.ID) != store.GroupNeedsYou {
		t.Error("task did not move to NEEDS YOU NOW at its wake time")
	}
}

func TestAcceptanceEnterOpensWindowOrPrintsCommand(t *testing.T) {
	application := newTestApp(t)
	fakeRunnerOf(application).Respond = newFakeTmuxServer().respond
	task := createTask(t, application, store.Task{Title: "Review"})
	result, err := application.Resume(context.Background(), task.ID)
	if err != nil || result.WindowID == "" || result.AttachCommand != "tmux attach -t taskdeck" {
		t.Errorf("outside tmux: result = %+v, err = %v", result, err)
	}
	application.Tmux.Inside = func() bool { return true }
	result, err = application.Resume(context.Background(), task.ID)
	if err != nil || result.AttachCommand != "" || result.Started != "existing window" {
		t.Errorf("inside tmux: result = %+v, err = %v", result, err)
	}
}

func TestAcceptanceCodeTaskHasWorktreeAndClaudeWindow(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	application := newTestApp(t)
	repo := filepath.Join(t.TempDir(), "project")
	for _, arguments := range [][]string{
		{"init", "-q", repo},
		{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.test",
			"commit", "-q", "--allow-empty", "-m", "init"},
	} {
		if output, err := exec.Command("git", arguments...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", arguments, output)
		}
	}
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "git" {
			return runner.Exec{}.Run(context.Background(), command)
		}
		return server.respond(command)
	}
	result, err := application.Add(context.Background(), AddRequest{Title: "Retry logic",
		Kind: store.KindCode, Repo: repo, Ticket: "Retries fire twice", StartInvestigation: true})
	if err != nil {
		t.Fatal(err)
	}
	worktree := *result.Task.Worktree
	if info, err := os.Stat(filepath.Join(worktree, ".git")); err != nil || info.IsDir() {
		t.Errorf("worktree %s missing on disk", worktree)
	}
	window, _ := fakeRunnerOf(application).Find("tmux new-session")
	if valueAfter(window.Arguments, "-c") != worktree ||
		!strings.Contains(window.String(), "/usr/local/bin/claude --session-id") {
		t.Errorf("window = %s", window.String())
	}
}

func TestAcceptanceReopeningShowsSameTasksAndStatusLines(t *testing.T) {
	first := newTestApp(t)
	result, _ := first.Add(context.Background(), AddRequest{Title: "Review PR 42", Kind: store.KindReview})
	if _, err := first.Park(result.Task.ID, ParkRequest{Note: "gave feedback on comments 1-3"}); err != nil {
		t.Fatal(err)
	}
	reopened := newTestApp(t)
	reopened.Home, reopened.Store = first.Home, store.New(first.Home)
	before, _ := first.LoadBoard()
	after, _ := reopened.LoadBoard()
	render := func(board Board) string {
		var rows []string
		for _, section := range board.Sections {
			for _, ranked := range section.Tasks {
				rows = append(rows, section.Group.Title()+"|"+ranked.Task.Title+"|"+ranked.Task.StatusLine)
			}
		}
		return strings.Join(rows, "\n")
	}
	if render(before) != render(after) || !strings.Contains(render(after), "gave feedback on comments 1-3") {
		t.Errorf("before:\n%s\nafter:\n%s", render(before), render(after))
	}
}

func TestAcceptanceCorruptTaskShowsUnderBrokenAndNothingElseBreaks(t *testing.T) {
	application := newTestApp(t)
	good := createTask(t, application, store.Task{Title: "Still fine"})
	corrupt := filepath.Join(application.Store.TasksDir(), "20261101-101010.000")
	_ = os.MkdirAll(corrupt, 0o755)
	_ = os.WriteFile(filepath.Join(corrupt, "task.json"), []byte(`{"id": 12`), 0o644)
	board, err := application.SyncAndLoadBoard()
	if err != nil || len(board.Broken) != 1 || board.Broken[0].ID != "20261101-101010.000" {
		t.Fatalf("board broken = %+v, err = %v", board.Broken, err)
	}
	if groupOf(t, board, good.ID) != store.GroupInProgress {
		t.Error("good task not shown")
	}
	if _, err := application.Park(good.ID, ParkRequest{Note: "ok"}); err != nil {
		t.Errorf("park failed next to a broken task: %v", err)
	}
	if report := application.Doctor(); len(report.Broken) != 1 {
		t.Errorf("doctor broken = %+v", report.Broken)
	}
}
