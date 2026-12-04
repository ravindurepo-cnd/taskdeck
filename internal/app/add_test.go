package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskdeck/internal/store"
)

func TestAddPlainTask(t *testing.T) {
	application := newTestApp(t)
	result, err := application.Add(context.Background(), AddRequest{
		Title:      "  Send update to Priya ",
		Kind:       store.KindEmail,
		NextAction: "send before 17:00",
		Ticket:     "https://example.test/ticket/1\nmore detail",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := loadTask(t, application, result.Task.ID)
	if task.Title != "Send update to Priya" || task.Kind != store.KindEmail ||
		task.NextAction != "send before 17:00" || task.StaleAfter != "24h" ||
		task.Priority != store.DefaultPriority || task.Worktree != nil || task.Parked {
		t.Errorf("task = %+v", task)
	}
	ticket, _ := os.ReadFile(filepath.Join(application.Store.Dir(task.ID), "ticket.md"))
	if string(ticket) != "https://example.test/ticket/1\nmore detail\n" {
		t.Errorf("ticket.md = %q", ticket)
	}
	brief, _ := os.ReadFile(application.Store.BriefPath(task.ID))
	if !strings.HasPrefix(string(brief), "Goal: Send update to Priya\nNext action: send before 17:00\n"+
		"Ticket: https://example.test/ticket/1 (full text in ") {
		t.Errorf("brief.md = %q", brief)
	}
	if eventNames(t, application, task.ID) != "add" {
		t.Errorf("events = %s", eventNames(t, application, task.ID))
	}
}

func TestAddDefaultsAndValidation(t *testing.T) {
	application := newTestApp(t)
	result, err := application.Add(context.Background(), AddRequest{Title: "Something"})
	if err != nil || result.Task.Kind != store.KindOther {
		t.Errorf("result = %+v, %v", result, err)
	}
	if _, err := application.Add(context.Background(), AddRequest{Title: "   "}); err == nil {
		t.Error("empty title accepted")
	}
	if _, err := application.Add(context.Background(), AddRequest{Title: "x", Kind: "meeting"}); err == nil {
		t.Error("unknown kind accepted")
	}
}
