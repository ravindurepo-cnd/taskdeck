package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// adoptFixture is a real repository with two linked worktrees (feature-one and fix_two),
// and an app whose git is real while claude, lsof and tmux are fakes.
type adoptFixture struct {
	application *App
	repo        string
	featureOne  string
	fixTwo      string
	lsofOutput  string
	briefError  error
	tmuxServer  *fakeTmuxServer
}

func newAdoptFixture(t *testing.T) *adoptFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fixture := &adoptFixture{
		application: newTestApp(t),
		repo:        filepath.Join(base, "project"),
		featureOne:  filepath.Join(base, "project-feature-one"),
		fixTwo:      filepath.Join(base, "project-fix_two"),
		tmuxServer:  newFakeTmuxServer(),
	}
	for _, arguments := range [][]string{
		{"init", "-q", fixture.repo},
		{"-C", fixture.repo, "-c", "user.name=test", "-c", "user.email=test@example.test",
			"commit", "-q", "--allow-empty", "-m", "init"},
		{"-C", fixture.repo, "worktree", "add", "-q", fixture.featureOne, "-b", "feature-one"},
		{"-C", fixture.repo, "worktree", "add", "-q", fixture.fixTwo, "-b", "fix_two"},
	} {
		if output, err := exec.Command("git", arguments...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", arguments, output)
		}
	}
	fakeRunnerOf(fixture.application).Respond = func(command runner.Command) (string, error) {
		switch command.Name {
		case "git":
			return runner.Exec{}.Run(context.Background(), command)
		case "lsof":
			return fixture.lsofOutput, nil
		case "/usr/local/bin/claude":
			if fixture.briefError != nil {
				return "", fixture.briefError
			}
			return "Goal: finish feature one\nNext action: open the PR\n", nil
		}
		return fixture.tmuxServer.respond(command)
	}
	return fixture
}

func (fixture *adoptFixture) writeSession(t *testing.T) (time.Time, time.Time) {
	t.Helper()
	started, finished := testNow.Add(-2*time.Hour), testNow.Add(-time.Hour)
	path := claudetest.Write(t, fixture.application.ClaudeProjectsRoot, fixture.featureOne, "session-1",
		claudetest.UserPrompt("build feature one", started),
		claudetest.AgentText("Feature one works. Should I open the PR?", finished, "end_turn"))
	ageTranscript(t, path)
	return started, finished
}

func TestAdoptWorktreeWithSession(t *testing.T) {
	fixture := newAdoptFixture(t)
	started, finished := fixture.writeSession(t)
	result, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: fixture.featureOne})
	if err != nil {
		t.Fatal(err)
	}
	task := loadTask(t, fixture.application, result.Task.ID)
	if task.Title != "feature one" || task.Kind != store.KindCode || !task.Parked ||
		*task.Worktree != fixture.featureOne || *task.Repo != fixture.repo ||
		!task.LastTouched.Equal(finished) || task.StatusLine != "Feature one works. Should I open the PR?" ||
		task.NextAction != "open the PR" {
		t.Errorf("task = %+v", task)
	}
	links, _ := fixture.application.Store.Sessions(task.ID)
	if result.SessionsLinked != 1 || len(links) != 1 || links[0].SessionID != "session-1" ||
		!links[0].Created.Equal(started) {
		t.Errorf("links = %+v", links)
	}
	brief, _ := os.ReadFile(fixture.application.Store.BriefPath(task.ID))
	if !strings.HasPrefix(string(brief), "Goal: finish feature one") {
		t.Errorf("brief = %q", brief)
	}
	if !strings.Contains(eventNames(t, fixture.application, task.ID), "adopted") {
		t.Errorf("events = %s", eventNames(t, fixture.application, task.ID))
	}
	if groupAfter(t, fixture.application, task.ID) != store.GroupParked {
		t.Error("an adopted task should start parked")
	}
}

func TestAdoptTwiceReturnsTheExistingTask(t *testing.T) {
	fixture := newAdoptFixture(t)
	first, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: fixture.featureOne})
	if err != nil {
		t.Fatal(err)
	}
	second, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: fixture.featureOne + "/"})
	if err != nil || !second.AlreadyAdopted || second.Task.ID != first.Task.ID {
		t.Errorf("second = %+v, err = %v", second, err)
	}
	if tasks, _, _ := fixture.application.Store.List(); len(tasks) != 1 {
		t.Errorf("adopting twice made %d tasks", len(tasks))
	}
}

func TestAdoptWithoutSessions(t *testing.T) {
	fixture := newAdoptFixture(t)
	result, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: fixture.fixTwo})
	if err != nil {
		t.Fatal(err)
	}
	task := loadTask(t, fixture.application, result.Task.ID)
	if task.Title != "fix two" || task.StatusLine != adoptedWithoutSession || result.SessionsLinked != 0 ||
		time.Since(task.LastTouched) > time.Hour {
		t.Errorf("task = %+v", task)
	}
	if _, called := fakeRunnerOf(fixture.application).Find("/usr/local/bin/claude"); called {
		t.Error("a brief was requested without any session")
	}
}

func TestAdoptNotesASessionStillOpen(t *testing.T) {
	fixture := newAdoptFixture(t)
	fixture.writeSession(t)
	fixture.lsofOutput = "p123\nn" + fixture.featureOne + "\n"
	result, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: fixture.featureOne})
	if err != nil || result.Task.StatusLine != sessionStillOpen {
		t.Errorf("result = %+v, err = %v", result, err)
	}
}

func TestAdoptBriefFailureLeavesItEmpty(t *testing.T) {
	fixture := newAdoptFixture(t)
	fixture.writeSession(t)
	fixture.briefError = errors.New("claude -p: timed out")
	result, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: fixture.featureOne})
	if err != nil || result.BriefError == nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	brief, _ := os.ReadFile(fixture.application.Store.BriefPath(result.Task.ID))
	if len(brief) != 0 || !strings.Contains(eventNames(t, fixture.application, result.Task.ID), "brief_failed") {
		t.Errorf("brief = %q, events = %s", brief, eventNames(t, fixture.application, result.Task.ID))
	}
}

func TestAdoptRejectsWhatIsNotAWorktreeRoot(t *testing.T) {
	fixture := newAdoptFixture(t)
	subfolder := filepath.Join(fixture.featureOne, "docs")
	_ = os.MkdirAll(subfolder, 0o755)
	cases := map[string]string{
		subfolder:                              "is a folder inside the worktree",
		t.TempDir():                            "is not inside a git worktree",
		filepath.Join(fixture.repo, "deleted"): "git worktree prune",
	}
	for path, expected := range cases {
		if _, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: path}); err == nil ||
			!strings.Contains(err.Error(), expected) {
			t.Errorf("Adopt(%s) err = %v; want %q", path, err, expected)
		}
	}
}

func TestScanSkipsMainWorktreeAndAdoptedOnes(t *testing.T) {
	fixture := newAdoptFixture(t)
	fixture.writeSession(t)
	if _, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: fixture.fixTwo}); err != nil {
		t.Fatal(err)
	}
	candidates, err := fixture.application.ScanAdoptable(context.Background(), fixture.repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].Worktree.Path != fixture.featureOne ||
		candidates[0].Worktree.BranchName() != "feature-one" || candidates[0].Sessions != 1 ||
		candidates[0].LastCommit.IsZero() {
		t.Errorf("candidates = %+v", candidates)
	}
}

func TestAdoptedTaskResumesWithClaudeResume(t *testing.T) {
	fixture := newAdoptFixture(t)
	fixture.writeSession(t)
	result, err := fixture.application.Adopt(context.Background(), AdoptRequest{Path: fixture.featureOne})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.application.Resume(context.Background(), result.Task.ID); err != nil {
		t.Fatal(err)
	}
	window, _ := fakeRunnerOf(fixture.application).Find("tmux -L taskdeck new-session")
	if !strings.HasSuffix(window.String(), "--resume session-1") || valueAfter(window.Arguments, "-c") != fixture.featureOne {
		t.Errorf("window = %s", window.String())
	}
}

func TestParseSelection(t *testing.T) {
	cases := map[string]string{"1,3-5": "1 3 4 5", "all": "1 2 3 4 5", " 2 , 2-3 ": "2 3", "": ""}
	for text, expected := range cases {
		selection, err := ParseSelection(text, 5)
		var rendered []string
		for _, position := range selection {
			rendered = append(rendered, string(rune('0'+position)))
		}
		if err != nil || strings.Join(rendered, " ") != expected {
			t.Errorf("ParseSelection(%q) = %v, %v; want %s", text, selection, err, expected)
		}
	}
	for _, bad := range []string{"0", "6", "3-1", "x"} {
		if _, err := ParseSelection(bad, 5); err == nil {
			t.Errorf("ParseSelection(%q) should fail", bad)
		}
	}
}

func TestParseWorktreeList(t *testing.T) {
	output := "worktree /repo\nHEAD 1111111111\nbranch refs/heads/main\n\n" +
		"worktree /repo-x\nHEAD 2222222222\ndetached\n\nworktree /gone\nHEAD 3333333\nbranch refs/heads/gone\nprunable gitdir file points to non-existent location\n"
	worktrees := parseWorktreeList(output)
	if len(worktrees) != 3 || worktrees[0].BranchName() != "main" ||
		worktrees[1].BranchName() != "detached at 2222222" || !worktrees[2].Prunable {
		t.Errorf("worktrees = %+v", worktrees)
	}
}
