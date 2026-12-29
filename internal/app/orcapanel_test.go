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

// answerOrcaWorkspaces answers orca as running with these workspaces and no terminals, and tmux
// like an empty server.
func answerOrcaWorkspaces(application *App, workspaces ...string) {
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name != "orca" {
			return server.respond(command)
		}
		switch strings.Join(command.Arguments[:2], " ") {
		case "status --json":
			return `{"ok":true,"result":{"runtime":{"reachable":true}}}`, nil
		case "worktree ps":
			var rows []string
			for _, workspace := range workspaces {
				rows = append(rows, `{"worktreeId":"r::`+workspace+`","path":"`+workspace+`"}`)
			}
			return `{"ok":true,"result":{"worktrees":[` + strings.Join(rows, ",") + `]}}`, nil
		case "terminal list":
			return noOrcaTerminals, nil
		case "terminal create":
			return `{"ok":true,"result":{"terminal":{"handle":"term_new"}}}`, nil
		}
		return `{"ok":true,"result":{}}`, nil
	}
}

func TestChatInAFolderOrcaDoesNotListOpensInTheEnclosingWorkspace(t *testing.T) {
	application := newTestApp(t)
	application.Here = store.SurfaceOrca
	repo := t.TempDir()
	folder := filepath.Join(repo, ".claude", "worktrees", "a")
	_ = os.MkdirAll(folder, 0o755)
	task, _ := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) { chat.Directory = folder })
	answerOrcaWorkspaces(application, repo, repo+"-other")
	if _, err := application.OpenChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	create, created := fakeRunnerOf(application).Find("orca terminal create")
	command := valueAfter(create.Arguments, "--command")
	if !created || valueAfter(create.Arguments, "--worktree") != "path:"+repo ||
		!strings.HasPrefix(command, `'sh' '-c' 'cd "$0" && exec "$@"' '`+folder+`'`) {
		t.Errorf("create = %s", create.String())
	}
	if chat := chatNamed(t, application, task.ID, "c1"); chat.OrcaHome != repo || chat.Surface != store.SurfaceOrca {
		t.Errorf("chat = %+v", chat)
	}
}

func TestNoOrcaWorkspaceForTheFolderIsAClearError(t *testing.T) {
	application := newTestApp(t)
	application.Here = store.SurfaceOrca
	task, folder := codeTaskWithMainChat(t, application, false, nil)
	answerOrcaWorkspaces(application, t.TempDir())
	_, err := application.OpenChat(context.Background(), task.ID, "c1", true)
	if err == nil || err.Error() != "Orca has no workspace for "+folder+"; add the folder to Orca, or open the chat from the terminal home" {
		t.Errorf("err = %v", err)
	}
}

func TestWriteBackSkipsSharedWorkspaces(t *testing.T) {
	application := newTestApp(t)
	repo := t.TempDir()
	orcaTaskForWriteBack(t, application, func(chat *store.Chat) {
		chat.OrcaHome, chat.Directory = repo, filepath.Join(repo, ".claude", "worktrees", "a")
	})
	refreshAndWait(t, application)
	for _, line := range fakeRunnerOf(application).CommandLines() {
		if strings.Contains(line, "orca worktree set") {
			t.Errorf("wrote to a shared workspace: %s", line)
		}
	}
}

func TestAskOpensInOrcaFromThePanel(t *testing.T) {
	application := newTestApp(t)
	answerOrcaWorkspaces(application, filepath.Dir(application.Home))
	if err := application.OpenAssistantInOrca(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	create, created := fakeRunnerOf(application).Find("orca terminal create")
	if !created || valueAfter(create.Arguments, "--worktree") != "path:"+filepath.Dir(application.Home) ||
		valueAfter(create.Arguments, "--title") != "✦ Ask" || !strings.Contains(create.String(), "--focus") ||
		!strings.HasPrefix(valueAfter(create.Arguments, "--command"), `'sh' '-c' 'cd "$0" && exec "$@"' '`+application.Home+`'`) {
		t.Errorf("create = %s", create.String())
	}
}

func TestAskWithoutAnOrcaWorkspaceSaysWhatToAdd(t *testing.T) {
	application := newTestApp(t)
	answerOrcaWorkspaces(application)
	if err := application.OpenAssistantInOrca(context.Background(), false); err == nil ||
		err.Error() != "Add the folder ~/.taskdeck to Orca to use Ask here" {
		t.Errorf("err = %v", err)
	}
}

func TestHandoffWithoutAChatHandsOffTheMain(t *testing.T) {
	application, task, _, _ := flowFixture(t, store.SurfaceTmux, false)
	caller, err := application.CallerFor(task.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	started, _, err := application.Handoff(context.Background(), HandoffRequest{Caller: caller, Brief: "Goal: x"})
	if err != nil || started.Name != "main (2)" || !started.Main {
		t.Errorf("started = %+v, err = %v", started, err)
	}
	if old := chatNamed(t, application, task.ID, "c1"); !old.Retired {
		t.Errorf("old = %+v", old)
	}
}

var _ = errors.New
