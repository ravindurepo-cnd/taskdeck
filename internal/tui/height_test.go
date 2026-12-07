package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"taskdeck/internal/store"
)

// TestViewAlwaysFitsTheTerminal draws a busy card on small terminals: the whole screen must
// fit, or bubbletea scrolls it and leaves stale lines behind.
func TestViewAlwaysFitsTheTerminal(t *testing.T) {
	application, _ := newTestApplication(t, false)
	worktree := "/Users/me/orca/workspaces/cut-and-dry/delivery-day-issue"
	task := &store.Task{Title: "delivery day issue", Kind: store.KindCode, Worktree: &worktree,
		StatusLine: strings.Repeat("Do you want me to update the tracker and the saved PR plan to match? ", 2),
		NextAction: strings.Repeat("Decide if blank Butterfield location days are intended before PR 2. ", 2)}
	if err := application.Store.Create(task, testNow); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Novic notifications", "routes+ times staging", "tdb 35 invalid warehouse", "driver app links"} {
		addTask(t, application, title, store.KindOther)
	}
	brief := "About: " + strings.Repeat("Some distributor syncs save no delivery days when their feed has no usable day. ", 4)
	_ = os.WriteFile(application.Store.BriefPath(task.ID), []byte(brief), 0o644)
	for _, size := range [][2]int{{160, 40}, {160, 30}, {150, 24}, {120, 20}, {100, 16}, {80, 24}, {60, 18}} {
		model := openModel(application)
		model.width, model.height = size[0], size[1]
		for index, ranked := range model.rows {
			if ranked.Task.ID == task.ID {
				model.moveCursorTo(index)
			}
		}
		view := model.View()
		if height := lipgloss.Height(view); height > size[1] {
			t.Errorf("%dx%d: the view is %d lines tall", size[0], size[1], height)
		}
		for number, line := range strings.Split(view, "\n") {
			if width := ansi.StringWidth(line); width >= size[0] {
				t.Errorf("%dx%d: line %d is %d wide", size[0], size[1], number, width)
				break
			}
		}
		if !strings.Contains(ansi.Strip(view), "taskdeck") {
			t.Errorf("%dx%d: the header is gone", size[0], size[1])
		}
	}
}
