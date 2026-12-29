package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// gitRepository is a repository with one commit of a.txt, in a folder of its own.
func gitRepository(t *testing.T) string {
	t.Helper()
	folder := t.TempDir()
	for _, arguments := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"}} {
		runGit(t, folder, arguments...)
	}
	writeFile(t, filepath.Join(folder, "a.txt"), "one\n")
	runGit(t, folder, "add", "a.txt")
	runGit(t, folder, "commit", "-q", "-m", "first")
	return folder
}

func runGit(t *testing.T, folder string, arguments ...string) string {
	t.Helper()
	output, err := exec.Command("git", append([]string{"-C", folder}, arguments...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", arguments, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// passGitThrough runs git for real and answers everything else with nothing.
func passGitThrough(application *App) {
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "git" {
			return runner.Exec{}.Run(context.Background(), command)
		}
		return "", nil
	}
}

func chatInRepository(t *testing.T, application *App) (*store.Task, store.Chat, string) {
	t.Helper()
	repository := gitRepository(t)
	task, _ := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) { chat.Directory = repository })
	return task, chatsOf(t, application, task.ID)[0], repository
}

func TestSnapshotRecordsTheFolderWithoutTouchingIt(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	task, chat, repository := chatInRepository(t, application)
	writeFile(t, filepath.Join(repository, "a.txt"), "two\n")
	writeFile(t, filepath.Join(repository, "b.txt"), "new\n")
	statusBefore := runGit(t, repository, "status", "--porcelain")
	if err := application.recordSnapshot(context.Background(), task.ID, chat); err != nil {
		t.Fatal(err)
	}
	snapshots := chatsOf(t, application, task.ID)[0].Snapshots
	if len(snapshots) != 1 {
		t.Fatalf("snapshots = %+v", snapshots)
	}
	commit := snapshots[0].Commit
	if files := runGit(t, repository, "ls-tree", "-r", "--name-only", commit); files != "a.txt\nb.txt" {
		t.Errorf("snapshot files = %q", files)
	}
	if content := runGit(t, repository, "show", commit+":a.txt"); content != "two" {
		t.Errorf("a.txt in the snapshot = %q", content)
	}
	if statusAfter := runGit(t, repository, "status", "--porcelain"); statusAfter != statusBefore {
		t.Errorf("the folder changed: %q → %q", statusBefore, statusAfter)
	}
	if refs := runGit(t, repository, "for-each-ref", "--format=%(objectname)", "refs/taskdeck/snapshots/"); refs != commit {
		t.Errorf("refs = %q", refs)
	}
}

func TestSnapshotSkipsAnUnchangedFolder(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	task, chat, _ := chatInRepository(t, application)
	for range 2 {
		if err := application.recordSnapshot(context.Background(), task.ID, chatsOf(t, application, task.ID)[0]); err != nil {
			t.Fatal(err)
		}
	}
	_ = chat
	if snapshots := chatsOf(t, application, task.ID)[0].Snapshots; len(snapshots) != 1 {
		t.Errorf("snapshots = %+v", snapshots)
	}
}

func TestSnapshotsKeepTheNewestTwenty(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	task, _, repository := chatInRepository(t, application)
	for turn := range 21 {
		writeFile(t, filepath.Join(repository, "a.txt"), "turn "+strconv.Itoa(turn)+"\n")
		if err := application.recordSnapshot(context.Background(), task.ID, chatsOf(t, application, task.ID)[0]); err != nil {
			t.Fatal(err)
		}
	}
	snapshots := chatsOf(t, application, task.ID)[0].Snapshots
	refs := strings.Split(runGit(t, repository, "for-each-ref", "--format=%(refname)", "refs/taskdeck/snapshots/"), "\n")
	if len(snapshots) != 20 || len(refs) != 20 {
		t.Errorf("%d snapshots, %d refs", len(snapshots), len(refs))
	}
	if content := runGit(t, repository, "show", snapshots[19].Commit+":a.txt"); content != "turn 20" {
		t.Errorf("newest snapshot holds %q", content)
	}
}

func TestSnapshotsRunInTheBackground(t *testing.T) {
	application := newTestApp(t)
	task, _, repository := chatInRepository(t, application)
	claudetest.Write(t, application.ClaudeProjectsRoot, repository, firstSessionID,
		claudetest.UserPrompt("go", testNow.Add(-2*time.Minute)), claudetest.AgentText("Done.", testNow.Add(-time.Minute), "end_turn"))
	release := make(chan struct{})
	fakeRunnerOf(application).RespondContext = func(ctx context.Context, command runner.Command) (string, error) {
		if command.Name == "git" && len(command.Arguments) > 0 && command.Arguments[0] == "add" {
			<-release
		}
		if command.Name == "git" {
			return runner.Exec{}.Run(ctx, command)
		}
		return "", nil
	}
	finished := make(chan struct{})
	go func() {
		_, _ = application.Sync()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("a sync waited for a slow snapshot")
	}
	close(release)
	application.WaitForSnapshots()
	if snapshots := chatsOf(t, application, task.ID)[0].Snapshots; len(snapshots) != 1 {
		t.Errorf("snapshots = %+v", snapshots)
	}
}

func TestNewTaskRecordsItsBase(t *testing.T) {
	application, caller := chatCallerInRepo(t)
	result, err := application.Add(context.Background(), AddRequest{Title: "Backfill", Kind: store.KindCode, Base: "main",
		Brief: "Goal: backfill", Caller: &caller})
	if err != nil || result.Task.Base != "main" {
		t.Errorf("task = %+v, err = %v", result.Task, err)
	}
	if reloaded := loadTask(t, application, result.Task.ID); reloaded.Base != "main" {
		t.Errorf("saved task = %+v", reloaded)
	}
}

func TestSnapshotKeepsForceAddedIgnoredFiles(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	task, chat, repository := chatInRepository(t, application)
	writeFile(t, filepath.Join(repository, ".gitignore"), "secret.txt\n")
	runGit(t, repository, "add", ".gitignore")
	runGit(t, repository, "commit", "-q", "-m", "ignore")
	writeFile(t, filepath.Join(repository, "secret.txt"), "staged on purpose\n")
	runGit(t, repository, "add", "-f", "secret.txt")
	if err := application.recordSnapshot(context.Background(), task.ID, chat); err != nil {
		t.Fatal(err)
	}
	commit := chatsOf(t, application, task.ID)[0].Snapshots[0].Commit
	if files := runGit(t, repository, "ls-tree", "-r", "--name-only", commit); !strings.Contains(files, "secret.txt") {
		t.Errorf("snapshot files = %q", files)
	}
}

func TestSnapshotLeavesOutBigUntrackedFiles(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	original := snapshotBigFileBytes
	snapshotBigFileBytes = 100
	defer func() { snapshotBigFileBytes = original }()
	task, chat, repository := chatInRepository(t, application)
	writeFile(t, filepath.Join(repository, "dump.sql"), strings.Repeat("x", 200))
	writeFile(t, filepath.Join(repository, "small.txt"), "small\n")
	if err := application.recordSnapshot(context.Background(), task.ID, chat); err != nil {
		t.Fatal(err)
	}
	commit := chatsOf(t, application, task.ID)[0].Snapshots[0].Commit
	if files := runGit(t, repository, "ls-tree", "-r", "--name-only", commit); files != "a.txt\nsmall.txt" {
		t.Errorf("snapshot files = %q", files)
	}
}

func TestSnapshotsOfOneChatRunOneAtATime(t *testing.T) {
	application := newTestApp(t)
	task, chat, repository := chatInRepository(t, application)
	writeFile(t, filepath.Join(repository, "a.txt"), "changed\n")
	arrived := make(chan struct{}, 2)
	fakeRunnerOf(application).RespondContext = func(ctx context.Context, command runner.Command) (string, error) {
		if command.Name == "git" && len(command.Arguments) > 0 && command.Arguments[0] == "add" {
			arrived <- struct{}{}
			deadline := time.After(time.Second)
			for len(arrived) < 2 {
				select {
				case <-deadline:
					return runner.Exec{}.Run(ctx, command)
				case <-time.After(10 * time.Millisecond):
				}
			}
		}
		if command.Name == "git" {
			return runner.Exec{}.Run(ctx, command)
		}
		return "", nil
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- application.recordSnapshot(context.Background(), task.ID, chat) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if snapshots := chatsOf(t, application, task.ID)[0].Snapshots; len(snapshots) != 1 {
		t.Errorf("two snapshots of one folder state: %+v", snapshots)
	}
}
