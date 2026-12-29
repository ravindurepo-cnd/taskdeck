package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

func TestDoneArchivesAndKeepsWorktreeAndSessions(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	finished, err := application.Done(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(application.Store.Dir(task.ID)); !os.IsNotExist(err) {
		t.Error("task folder still under tasks/")
	}
	archivedFolder := filepath.Join(application.Store.ArchiveDir(), task.ID)
	if _, err := os.Stat(filepath.Join(archivedFolder, "sessions", "session-1.json")); err != nil {
		t.Error("session link not archived")
	}
	if _, err := os.Stat(worktree); err != nil {
		t.Error("worktree removed")
	}
	archived := application.Store.ListArchived()
	if len(archived) != 1 || !archived[0].Done || !finished.Done {
		t.Errorf("archived = %+v", archived)
	}
	if DescribeDone(*finished) != "archived Retry logic; worktree left at "+worktree {
		t.Errorf("DescribeDone = %q", DescribeDone(*finished))
	}
	if _, err := application.Done(task.ID); err == nil {
		t.Error("done twice should fail")
	}
}

func TestSyncTakesNewerAgentActivity(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	activity := testNow.Add(-10 * time.Minute)
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("fix it", activity.Add(-time.Minute)),
		claudetest.AgentText("Fixed.\nShould I also add jitter?", activity, "end_turn"))
	result, err := application.Sync()
	if err != nil || result.Changed != 1 || len(result.FinishedTurns) != 1 {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	synced := mainChatOf(t, application, task.ID)
	if synced.StatusLine != "Should I also add jitter?" || synced.State != store.ChatDone ||
		!synced.LastActivity.Equal(activity) {
		t.Errorf("synced = %+v", synced)
	}
	if result, _ := application.Sync(); result.Changed != 0 {
		t.Errorf("second sync changed %d tasks", result.Changed)
	}
}

func TestSyncAgentWorkingClearsNeedsMe(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	main := mainChatOf(t, application, task.ID)
	main.NeedsMe = true
	putChat(t, application, task.ID, main)
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("yes, add jitter", testNow.Add(-time.Minute)),
		claudetest.AgentText("Adding jitter now.", testNow.Add(-30*time.Second), "tool_use"),
		claudetest.AgentToolUse(testNow.Add(-30*time.Second)))
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	synced := mainChatOf(t, application, task.ID)
	if synced.NeedsMe || synced.StatusLine != "Adding jitter now." || synced.State != store.ChatWorking {
		t.Errorf("synced = %+v", synced)
	}
}

func TestSyncKeepsUserStatusWhenSessionIsOlder(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.AgentText("Old agent message.", testNow.Add(-5*time.Hour), "end_turn"))
	if _, err := application.Park(task.ID, ParkRequest{Note: "typed by me"}); err != nil {
		t.Fatal(err)
	}
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	if status := loadTask(t, application, task.ID).StatusLine; status != "typed by me" {
		t.Errorf("status = %q", status)
	}
}

func TestDoctorReport(t *testing.T) {
	application := newTestApp(t)
	application.LookPath = func(file string) (string, error) {
		if file == "tmux" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + file, nil
	}
	codeTaskWithSession(t, application, "never-used")
	passed := testNow.Add(-time.Minute)
	woken := createTask(t, application, store.Task{Title: "Wake me", Parked: true, WakeAt: &passed})
	brokenFolder := filepath.Join(application.Store.TasksDir(), "20261101-101010.000")
	_ = os.MkdirAll(brokenFolder, 0o755)
	_ = os.WriteFile(filepath.Join(brokenFolder, "task.json"), []byte("{"), 0o644)
	finished, worktree := codeTaskWithSession(t, application, "finished-session")
	if _, err := application.Done(finished.ID); err != nil {
		t.Fatal(err)
	}
	report := application.Doctor()
	if !report.HasProblems() || len(report.MissingTools) != 1 || len(report.Broken) != 1 ||
		len(report.MissingTranscripts) != 1 || len(report.Woken) != 1 ||
		report.Woken[0].ID != woken.ID || len(report.StaleWorktrees) != 1 {
		t.Errorf("report = %+v", report)
	}
	text := report.Format()
	for _, expected := range []string{
		"FAIL  missing on PATH: tmux", "FAIL  broken task 20261101-101010.000",
		"no transcript for session never-used", "woke up: Wake me",
		"worktree can be removed: " + worktree + " (archived: Retry logic)",
	} {
		if !strings.Contains(text, expected) {
			t.Errorf("report lacks %q:\n%s", expected, text)
		}
	}
}

func TestLoadBoardShowsProblemsAndNotes(t *testing.T) {
	application := newTestApp(t)
	application.LookPath = func(file string) (string, error) { return "", errors.New("not found") }
	application.ConfigProblem = "config.json: unexpected end of JSON input"
	task, _ := codeTaskWithSession(t, application, "never-used")
	board, err := application.LoadBoard()
	if err != nil {
		t.Fatal(err)
	}
	if len(board.Problems) != 2 || board.Problems[0] != "missing on PATH: tmux, claude, git" ||
		board.Notes[task.ID] != "no transcript for session never-us" {
		t.Errorf("board problems = %q, notes = %v", board.Problems, board.Notes)
	}
}

func TestToggleNeedsMe(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Blocked"})
	toggled, err := application.ToggleNeedsMe(task.ID)
	if err != nil || !toggled.NeedsMe {
		t.Fatalf("toggled = %+v, %v", toggled, err)
	}
	group, reason := store.Classify(*loadTask(t, application, task.ID), testNow, 24*time.Hour)
	if group != store.GroupNeedsYou || reason != "waiting on you" {
		t.Errorf("group = %s, reason = %q", group.Title(), reason)
	}
}

func TestDoctorAsksForANewerOrcaForThePanel(t *testing.T) {
	for version, wantNote := range map[string]bool{"1.4.237": true, "1.4.324": false, "1.10.0": false} {
		application := newTestApp(t)
		fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
			if command.Name == "orca" && len(command.Arguments) == 1 && command.Arguments[0] == "--version" {
				return version + "\n", nil
			}
			return "", nil
		}
		report := application.Doctor().Format()
		if strings.Contains(report, "Update Orca to 1.4.291 or newer to use the taskdeck panel") != wantNote {
			t.Errorf("Orca %s:\n%s", version, report)
		}
	}
}

func TestDoctorAsksForNeovim(t *testing.T) {
	for _, neovimInstalled := range []bool{false, true} {
		application := newTestApp(t)
		application.LookPath = func(file string) (string, error) {
			if file == "nvim" && !neovimInstalled {
				return "", errors.New("not found")
			}
			return "/usr/bin/" + file, nil
		}
		report := application.Doctor()
		if hasNote := strings.Contains(report.Format(), "note  install Neovim (nvim) to walk through changes"); hasNote == neovimInstalled {
			t.Errorf("Neovim installed %v:\n%s", neovimInstalled, report.Format())
		}
		if !neovimInstalled && report.HasProblems() {
			t.Error("a missing Neovim counts as a problem; it is optional")
		}
	}
}
