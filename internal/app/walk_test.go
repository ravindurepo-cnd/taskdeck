package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"taskdeck/internal/store"
)

func TestWalkInfoNamesTheThreeRanges(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	task, _, repository := chatInRepository(t, application)
	start := runGit(t, repository, "rev-parse", "HEAD")
	runGit(t, repository, "checkout", "-q", "-b", "feature")
	writeFile(t, filepath.Join(repository, "a.txt"), "feature\n")
	runGit(t, repository, "commit", "-q", "-am", "second")
	head := runGit(t, repository, "rev-parse", "HEAD")
	task.Base = "main"
	_ = application.Store.Save(task)
	for _, content := range []string{"turn one\n", "turn two\n"} {
		writeFile(t, filepath.Join(repository, "a.txt"), content)
		if err := application.recordSnapshot(context.Background(), task.ID, chatsOf(t, application, task.ID)[0]); err != nil {
			t.Fatal(err)
		}
	}
	chat := chatsOf(t, application, task.ID)[0]
	info, err := application.WalkInfo(context.Background(), Caller{Task: *loadTask(t, application, task.ID), Chat: chat})
	if err != nil {
		t.Fatal(err)
	}
	if info.TicketFrom != start || info.CommitFrom != head || info.LastTurnFrom != chat.Snapshots[0].Commit ||
		info.Folder != repository || info.TaskID != task.ID || info.ChatID != "c1" || info.TurnSnapshots != 2 {
		t.Errorf("info = %+v (start %s, head %s)", info, start, head)
	}
}

func TestWalkInfoWithOneSnapshotHasNoLastTurn(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	task, chat, repository := chatInRepository(t, application)
	writeFile(t, filepath.Join(repository, "a.txt"), "changed\n")
	_ = application.recordSnapshot(context.Background(), task.ID, chat)
	info, err := application.WalkInfo(context.Background(), Caller{Task: *task, Chat: chatsOf(t, application, task.ID)[0]})
	if err != nil || info.LastTurnFrom != "" || info.TurnSnapshots != 1 {
		t.Errorf("info = %+v, err = %v", info, err)
	}
}

func TestWalkCommandKeepsTheDebugBridgeOut(t *testing.T) {
	application := newTestApp(t)
	task, folder := codeTaskWithMainChat(t, application, false, nil)
	launch, err := application.WalkCommand(Caller{Task: *task, Chat: chatsOf(t, application, task.ID)[0]}, "ticket", "/plugins/taskdeck walk")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(launch.Command, "\n")
	if launch.Directory != folder || launch.Command[0] != "nvim" ||
		!strings.Contains(joined, "lua package.preload['claude-dap'] = function() return { setup = function() end } end") ||
		!strings.Contains(joined, "set shortmess+=A") ||
		!strings.Contains(joined, "vim.opt.rtp:prepend([==[/plugins/taskdeck walk]==])") ||
		!strings.Contains(joined, "dofile([==[/plugins/taskdeck walk]==] .. '/plugin/taskdeck-walk.lua')") ||
		launch.Command[len(launch.Command)-1] != "TaskdeckWalk ticket" {
		t.Errorf("launch = %+v", launch)
	}
	environment := strings.Join(launch.Environment, "\n")
	if !strings.Contains(environment, "TASKDECK_WALK_TASK="+task.ID) || !strings.Contains(environment, "TASKDECK_WALK_LAUNCHED=1") || !strings.Contains(environment, "TASKDECK_WALK_CHAT=c1") ||
		!strings.Contains(environment, "TASKDECK_WALK_CLAUDE=") || !strings.Contains(environment, "TASKDECK_WALK_TASKDECK=") {
		t.Errorf("environment = %q", launch.Environment)
	}
	if bare, _ := application.WalkCommand(Caller{Task: *task, Chat: chatsOf(t, application, task.ID)[0]}, "", "/p"); bare.Command[len(bare.Command)-1] != "TaskdeckWalk" {
		t.Errorf("no mode = %q", bare.Command)
	}
}

func TestInstallWalkPluginWritesTheFiles(t *testing.T) {
	home := t.TempDir()
	files := fstest.MapFS{
		"nvim-plugin/lua/taskdeck-walk/init.lua": {Data: []byte("return {}\n")},
		"nvim-plugin/plugin/taskdeck-walk.lua":   {Data: []byte("-- command\n")},
	}
	folder, err := InstallWalkPlugin(files, home)
	if err != nil || folder != filepath.Join(home, "nvim", "taskdeck-walk") {
		t.Fatalf("folder = %q, err = %v", folder, err)
	}
	if data, err := os.ReadFile(filepath.Join(folder, "lua", "taskdeck-walk", "init.lua")); err != nil || string(data) != "return {}\n" {
		t.Errorf("init.lua = %q, err = %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(folder, "plugin", "taskdeck-walk.lua")); err != nil {
		t.Error(err)
	}
}

var _ = store.KindCode

func TestWalkInfoForAFolderNoTaskKnows(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	repository := gitRepository(t)
	start := runGit(t, repository, "rev-parse", "HEAD")
	runGit(t, repository, "checkout", "-q", "-b", "feature")
	writeFile(t, filepath.Join(repository, "a.txt"), "feature\n")
	runGit(t, repository, "commit", "-q", "-am", "second")
	caller, err := application.WalkCallerFor(repository)
	if err != nil {
		t.Fatal(err)
	}
	info, err := application.WalkInfo(context.Background(), caller)
	resolvedRepository, _ := filepath.EvalSymlinks(repository)
	if err != nil || info.Folder != resolvedRepository || info.TaskID != "" || info.Title != filepath.Base(repository) ||
		info.TicketFrom != start || info.LastTurnFrom != "" {
		t.Errorf("info = %+v, err = %v", info, err)
	}
	if _, err := application.WalkCallerFor(t.TempDir()); err == nil || err.Error() != "this folder is not in a git repository" {
		t.Errorf("err = %v", err)
	}
}

func TestWalkInfoNamesWhereTheWalkthroughIsSaved(t *testing.T) {
	application := newTestApp(t)
	passGitThrough(application)
	task, chat, _ := chatInRepository(t, application)
	info, err := application.WalkInfo(context.Background(), Caller{Task: *task, Chat: chat})
	if err != nil || info.SaveFile != filepath.Join(application.Home, "walkthroughs", task.ID, "c1.json") {
		t.Errorf("save file = %q, err = %v", info.SaveFile, err)
	}
	loose, _ := application.WalkCallerFor(gitRepository(t))
	looseInfo, _ := application.WalkInfo(context.Background(), loose)
	if !strings.HasPrefix(looseInfo.SaveFile, filepath.Join(application.Home, "walkthroughs", "folders")+"/") {
		t.Errorf("folder save file = %q", looseInfo.SaveFile)
	}
}

func TestWalkSummaryReadsTheSavedWalkthrough(t *testing.T) {
	application := newTestApp(t)
	task, _ := codeTaskWithMainChat(t, application, false, nil)
	if summary := application.WalkSummary(task.ID, "c1"); summary.Saved {
		t.Errorf("summary before any walkthrough = %+v", summary)
	}
	saveFile := filepath.Join(application.Home, "walkthroughs", task.ID, "c1.json")
	_ = os.MkdirAll(filepath.Dir(saveFile), 0o755)
	_ = os.WriteFile(saveFile, []byte(`{"version":1,"explained":7,"updated":"2026-12-29T10:30:00Z"}`), 0o644)
	summary := application.WalkSummary(task.ID, "c1")
	if !summary.Saved || summary.Explained != 7 || summary.Updated.Format("01/02/06") != "12/29/26" {
		t.Errorf("summary = %+v", summary)
	}
}
