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

func TestOpenWalkGoesBackToAnOpenWalkthrough(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	answerOrcaAndTmux(application, server, false, "")
	task, _ := codeTaskWithMainChat(t, application, false, nil)
	application.Here = store.SurfaceTmux
	if _, err := application.OpenWalk(context.Background(), task.ID, "c1"); err != nil {
		t.Fatal(err)
	}
	opened := len(fakeRunnerOf(application).Commands())
	message, err := application.OpenWalk(context.Background(), task.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	var later []string
	for _, command := range fakeRunnerOf(application).Commands()[opened:] {
		later = append(later, command.String())
	}
	joined := strings.Join(later, "\n")
	if strings.Contains(joined, "new-window") || !strings.Contains(joined, "select-window") {
		t.Errorf("second open ran:\n%s", joined)
	}
	if message != "back to the walkthrough of Track 860" {
		t.Errorf("message = %q", message)
	}
}
