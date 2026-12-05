package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/runner"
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

func TestUpdateWithCheckBackWaitsInProgress(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Vendor reply", Parked: true})
	thursday := time.Date(2026, 12, 10, 9, 0, 0, 0, testNow.Location())
	updated, err := application.LogUpdate(task.ID, UpdateRequest{Text: "asked vendor", Turn: TurnOthers,
		WaitingOn: "the vendor", CheckBack: &thursday})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Parked || updated.WakeAt == nil || !updated.WakeAt.Equal(thursday) || updated.WaitingOn != "the vendor" {
		t.Errorf("updated = %+v", updated)
	}
	if groupAfter(t, application, task.ID) != store.GroupInProgress {
		t.Error("a check-back wait should stay in progress")
	}
	if group, _ := store.Classify(*loadTask(t, application, task.ID), thursday, 24*time.Hour); group != store.GroupNeedsYou {
		t.Error("the task should need me at its check-back time")
	}
	if DescribeUpdate(*updated, testNow) != "updated Vendor reply; waiting on the vendor, check back Thu 09:00" {
		t.Errorf("DescribeUpdate = %q", DescribeUpdate(*updated, testNow))
	}
}

func TestUpdateFromWordsUsesTheModelsReading(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Track 860", NeedsMe: true})
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if !strings.Contains(command.Stdin, "The update: released the hold, witign on circle ci, check in 15 mins") ||
			!strings.Contains(command.Stdin, "Now: Sat 12/05/26 00:29") {
			t.Errorf("input = %q", command.Stdin)
		}
		return `{"status": "Released the CircleCI hold; tests running", "next_action": "Check CircleCI results",
			"whose_move": "others", "waiting_on": "CircleCI", "check_back_minutes": 15, "ambiguous": false}`, nil
	}
	outcome, err := application.UpdateFromWords(context.Background(), task.ID, "released the hold, witign on circle ci, check in 15 mins")
	if err != nil {
		t.Fatal(err)
	}
	updated := outcome.Task
	if !outcome.Understood || updated.NeedsMe || updated.WaitingOn != "CircleCI" || updated.NextAction != "Check CircleCI results" ||
		updated.StatusLine != "Released the CircleCI hold; tests running" || !updated.WakeAt.Equal(testNow.Add(15*time.Minute)) {
		t.Errorf("outcome = %+v, task = %+v", outcome, updated)
	}
	if message := DescribeUpdateOutcome(outcome, testNow); message != "got it: waiting on CircleCI, check back 00:44 · next: Check CircleCI results" {
		t.Errorf("message = %q", message)
	}
	events, _ := application.Store.Events(task.ID)
	if last := events[len(events)-1]; last.Details["text"] != "released the hold, witign on circle ci, check in 15 mins" {
		t.Errorf("the typed words were not kept: %+v", last)
	}
}

func TestUpdateFromWordsFallsBackToRules(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Routes", NeedsMe: true})
	fakeRunnerOf(application).Respond = func(runner.Command) (string, error) { return "", errors.New("offline") }
	outcome, err := application.UpdateFromWords(context.Background(), task.ID, "waiting on circle ci, check in 15 mins")
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Understood || outcome.Task.NeedsMe || outcome.Task.WaitingOn != "circle ci" ||
		!outcome.Task.WakeAt.Equal(testNow.Add(15*time.Minute)) {
		t.Errorf("task = %+v", outcome.Task)
	}
}

func TestAmbiguousWordsKeepTheTasksPlace(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Doc", NeedsMe: true})
	fakeRunnerOf(application).Respond = func(runner.Command) (string, error) {
		return `{"status": "hmm", "whose_move": "", "ambiguous": true}`, nil
	}
	outcome, err := application.UpdateFromWords(context.Background(), task.ID, "hmm")
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Understood || !outcome.Task.NeedsMe || outcome.Task.StatusLine != "hmm" {
		t.Errorf("outcome = %+v", outcome)
	}
	if !strings.Contains(DescribeUpdateOutcome(outcome, testNow), "its place in the list stayed the same") {
		t.Errorf("message = %q", DescribeUpdateOutcome(outcome, testNow))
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
