package app

import (
	"context"
	"strings"
	"testing"

	"taskdeck/internal/store"
)

func TestOpenWalkInATmuxWindow(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	answerOrcaAndTmux(application, server, false, "")
	task, folder := codeTaskWithMainChat(t, application, false, nil)
	application.Here = store.SurfaceTmux
	message, err := application.OpenWalk(context.Background(), task.ID, "c1")
	if err != nil {
		t.Fatal(err)
	}
	window, found := fakeRunnerOf(application).Find("tmux -L taskdeck new-")
	line := window.String()
	if !found || !strings.Contains(line, "-n ⌕ Track 860") || !strings.Contains(line, "-c "+folder) ||
		!strings.Contains(line, "walk --task "+task.ID+" --chat c1") {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if _, selected := fakeRunnerOf(application).Find("tmux -L taskdeck select-window"); !selected {
		t.Errorf("the walkthrough window was not shown: %v", fakeRunnerOf(application).CommandLines())
	}
	if message != "walking through Track 860" {
		t.Errorf("message = %q", message)
	}
}

func TestOpenWalkInOrca(t *testing.T) {
	application := newTestApp(t)
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, "")
	task, folder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) { chat.OrcaHome = "" })
	application.Here = store.SurfaceOrca
	if _, err := application.OpenWalk(context.Background(), task.ID, ""); err != nil {
		t.Fatal(err)
	}
	created, found := fakeRunnerOf(application).Find("orca terminal create")
	if !found {
		t.Fatalf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	worktree, title, command := valueAfter(created.Arguments, "--worktree"), valueAfter(created.Arguments, "--title"), valueAfter(created.Arguments, "--command")
	if worktree != "path:"+folder || title != "⌕ Track 860" || !strings.Contains(command, "'walk' '--task' '"+task.ID+"' '--chat' 'c1'") {
		t.Errorf("worktree %q, title %q, command %q", worktree, title, command)
	}
}
