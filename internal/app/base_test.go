package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// answerRemoteHead makes git report the remote's default branch (none when empty).
func answerRemoteHead(application *App, remoteHead string) {
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "git" && strings.Contains(command.String(), "symbolic-ref") {
			if remoteHead == "" {
				return "", errors.New("fatal: ref refs/remotes/origin/HEAD is not a symbolic ref")
			}
			return remoteHead + "\n", nil
		}
		return "", nil
	}
}

func TestBaseFlagWins(t *testing.T) {
	application := newTestApp(t)
	answerRemoteHead(application, "origin/release")
	application.Config.BaseBranches = map[string]string{"/work/repo": "develop"}
	base, source, err := application.resolveBase(context.Background(), "/work/repo", "main")
	if err != nil || base != "main" || source != "--base" {
		t.Errorf("base = %q, source = %q, err = %v", base, source, err)
	}
}

func TestBaseFromConfigThenRemote(t *testing.T) {
	application := newTestApp(t)
	answerRemoteHead(application, "origin/release")
	application.Config.BaseBranches = map[string]string{"/work/repo": "main"}
	if base, source, err := application.resolveBase(context.Background(), "/work/repo", ""); err != nil || base != "main" ||
		source != "base_branches in config.json" {
		t.Errorf("config: base = %q, source = %q, err = %v", base, source, err)
	}
	application.Config.BaseBranches = nil
	if base, source, err := application.resolveBase(context.Background(), "/work/repo", ""); err != nil || base != "release" ||
		source != "the remote's default branch" {
		t.Errorf("remote: base = %q, source = %q, err = %v", base, source, err)
	}
}

func TestNoBaseIsAnError(t *testing.T) {
	application := newTestApp(t)
	answerRemoteHead(application, "")
	if _, _, err := application.resolveBase(context.Background(), "/work/repo", ""); err == nil || !strings.Contains(err.Error(), "pass --base") {
		t.Errorf("err = %v", err)
	}
}

func TestTaskFromAChatRecordsWhereItCameFrom(t *testing.T) {
	application, caller := chatCallerInRepo(t)
	result, err := application.Add(context.Background(), AddRequest{Title: "Backfill delivery days", Kind: store.KindCode,
		TicketKey: "PSUP-3200", Base: "main", Brief: "Goal: backfill", Caller: &caller})
	if err != nil {
		t.Fatal(err)
	}
	task := result.Task
	if task.SplitFrom != caller.Task.ID || *task.Repo != *caller.Task.Repo || task.Ticket != "PSUP-3200" {
		t.Errorf("task = %+v", task)
	}
	repo := *caller.Task.Repo
	if _, added := fakeRunnerOf(application).Find("git -C " + repo + " worktree add " + repo + "-backfill-delivery-days -b backfill-delivery-days main"); !added {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if !strings.Contains(result.Message, "from main (--base)") {
		t.Errorf("message = %q", result.Message)
	}
}

func TestCodeTaskStartsItsMainChat(t *testing.T) {
	application, caller := chatCallerInRepo(t)
	result, err := application.Add(context.Background(), AddRequest{Title: "Backfill", Kind: store.KindCode, Base: "main",
		Brief: "Goal: backfill", Caller: &caller})
	if err != nil {
		t.Fatal(err)
	}
	chats := chatsOf(t, application, result.Task.ID)
	if len(chats) != 1 || chats[0].ID != "c1" || chats[0].Name != "main" || !chats[0].Main {
		t.Fatalf("chats = %+v", chats)
	}
	window, _ := fakeRunnerOf(application).Find("tmux -L taskdeck new-session")
	if !strings.Contains(window.String(), "--session-id "+chats[0].SessionID) || !strings.Contains(window.String(), "Start by reading the brief: ") {
		t.Errorf("window = %s", window.String())
	}
	if brief, _ := os.ReadFile(filepath.Join(application.Store.BriefsDir(result.Task.ID), "c1.md")); strings.TrimSpace(string(brief)) != "Goal: backfill" {
		t.Errorf("brief = %q", brief)
	}
}

// chatCallerInRepo is a chat of a code task in a repo, answering git and tmux.
func chatCallerInRepo(t *testing.T) (*App, Caller) {
	t.Helper()
	application := newTestApp(t)
	repo, worktree := filepath.Join(t.TempDir(), "repo"), t.TempDir()
	task := createTask(t, application, store.Task{Title: "Delivery day", Kind: store.KindCode, Worktree: &worktree, Repo: &repo})
	chat := store.Chat{ID: "c1", Name: "main", Main: true, SessionID: firstSessionID, Directory: worktree, Surface: store.SurfaceTmux}
	_ = application.Store.SaveChats(task.ID, []store.Chat{chat})
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "git" && strings.Contains(command.String(), "rev-parse --show-toplevel") {
			return repo + "\n", nil
		}
		if command.Name == "git" {
			return "", nil
		}
		return server.respond(command)
	}
	return application, Caller{Task: *task, Chat: chat}
}

func TestBaseBranchesMatchThroughSymlinks(t *testing.T) {
	application := newTestApp(t)
	answerRemoteHead(application, "")
	linked := t.TempDir()
	resolved, err := filepath.EvalSymlinks(linked)
	if err != nil {
		t.Fatal(err)
	}
	application.Config.BaseBranches = map[string]string{linked: "main"}
	if base, _, err := application.resolveBase(context.Background(), resolved, ""); err != nil || base != "main" {
		t.Errorf("base = %q, err = %v (config key %s, repo %s)", base, err, linked, resolved)
	}
}

func TestStartedChatNamesItsAgent(t *testing.T) {
	application, caller := chatCallerInRepo(t)
	result, err := application.Add(context.Background(), AddRequest{Title: "Backfill", Kind: store.KindCode, Base: "main",
		Brief: "Goal: backfill", Caller: &caller})
	if err != nil || !strings.Contains(result.Message, "Backfill on backfill from main") {
		t.Errorf("message = %q, err = %v", result.Message, err)
	}
	if chats := chatsOf(t, application, result.Task.ID); chats[0].Agent != store.AgentClaude {
		t.Errorf("chat = %+v", chats[0])
	}
	plain, _ := application.Add(context.Background(), AddRequest{Title: "Plain", Kind: store.KindCode, Repo: "/typed"})
	if !strings.Contains(plain.Message, "claude is running") {
		t.Errorf("message = %q", plain.Message)
	}
}
