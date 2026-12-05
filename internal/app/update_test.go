package app

import (
	"strings"
	"testing"
	"time"

	"taskdeck/internal/store"
)

func groupAfter(t *testing.T, application *App, id string) store.Group {
	t.Helper()
	group, _ := store.Classify(*loadTask(t, application, id), testNow, 24*time.Hour)
	return group
}

func TestUpdateMineMovesToNeedsYou(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Send update to Priya", Kind: store.KindEmail,
		Parked: true})
	next := "send the final version"
	updated, err := application.LogUpdate(task.ID, UpdateRequest{
		Text: "Priya sent the numbers", NextAction: &next, Turn: TurnMine,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.NeedsMe || updated.Parked || updated.StatusLine != "Priya sent the numbers" ||
		updated.NextAction != "send the final version" || !updated.LastTouched.Equal(testNow) {
		t.Errorf("updated = %+v", updated)
	}
	if groupAfter(t, application, task.ID) != store.GroupNeedsYou {
		t.Error("a task that is my move should need me")
	}
	if DescribeUpdate(*updated, testNow) != "updated Send update to Priya; your move" {
		t.Errorf("DescribeUpdate = %q", DescribeUpdate(*updated, testNow))
	}
}

func TestUpdateWaitingOnOthersStaysInProgress(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Review", NeedsMe: true, NextAction: "keep"})
	updated, err := application.LogUpdate(task.ID, UpdateRequest{Text: "sent comments", Turn: TurnOthers})
	if err != nil {
		t.Fatal(err)
	}
	if updated.NeedsMe || updated.Parked || updated.NextAction != "keep" {
		t.Errorf("updated = %+v", updated)
	}
	if groupAfter(t, application, task.ID) != store.GroupInProgress {
		t.Error("waiting on others should be in progress")
	}
}

func TestUpdateWithCheckBackParksUntilThen(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Vendor reply"})
	thursday := time.Date(2026, 12, 10, 9, 0, 0, 0, testNow.Location())
	updated, err := application.LogUpdate(task.ID, UpdateRequest{Text: "asked vendor", Turn: TurnOthers,
		CheckBack: &thursday})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Parked || updated.WakeAt == nil || !updated.WakeAt.Equal(thursday) {
		t.Errorf("updated = %+v", updated)
	}
	if groupAfter(t, application, task.ID) != store.GroupParked {
		t.Error("a check-back time should park the task")
	}
	if group, _ := store.Classify(*loadTask(t, application, task.ID), thursday, 24*time.Hour); group != store.GroupNeedsYou {
		t.Error("the task should need me at its check-back time")
	}
	if DescribeUpdate(*updated, testNow) != "updated Vendor reply; check back Thu 09:00" {
		t.Errorf("DescribeUpdate = %q", DescribeUpdate(*updated, testNow))
	}
}

func TestUpdateNeedsText(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "x"})
	if _, err := application.LogUpdate(task.ID, UpdateRequest{Text: "  "}); err == nil {
		t.Error("empty update accepted")
	}
}

func TestEditTask(t *testing.T) {
	application := newTestApp(t)
	due := testNow.Add(24 * time.Hour)
	task := createTask(t, application, store.Task{Title: "Old", Due: &due})
	title, next := "New title", "call Priya"
	edited, err := application.EditTask(task.ID, EditRequest{Title: &title, NextAction: &next,
		ClearDue: true, Priority: 1})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Title != "New title" || edited.NextAction != "call Priya" || edited.Due != nil ||
		edited.Priority != 1 {
		t.Errorf("edited = %+v", edited)
	}
	blank := " "
	if _, err := application.EditTask(task.ID, EditRequest{Title: &blank}); err == nil {
		t.Error("blank title accepted")
	}
	if !strings.Contains(eventNames(t, application, task.ID), "edit") {
		t.Errorf("events = %s", eventNames(t, application, task.ID))
	}
}

func TestRecentActivityNewestFirst(t *testing.T) {
	application := newTestApp(t)
	result, _ := application.Add(t.Context(), AddRequest{Title: "Send update", Kind: store.KindEmail})
	_, _ = application.Park(result.Task.ID, ParkRequest{Note: "waiting on numbers"})
	_, _ = application.LogUpdate(result.Task.ID, UpdateRequest{Text: "numbers arrived", Turn: TurnMine})
	activities := application.RecentActivity(result.Task.ID, 2)
	if len(activities) != 2 || activities[0].Text != "numbers arrived" ||
		activities[1].Text != "Parked: waiting on numbers" {
		t.Errorf("activities = %+v", activities)
	}
}
