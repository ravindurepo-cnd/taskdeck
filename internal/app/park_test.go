package app

import (
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/store"
)

func TestParseParkLine(t *testing.T) {
	thursday := time.Date(2026, 12, 10, 9, 0, 0, 0, testNow.Location())
	cases := []struct {
		line     string
		note     string
		wakeAt   *time.Time
		hasError bool
	}{
		{line: "", note: ""},
		{line: "waiting on Priya", note: "waiting on Priya"},
		{line: "waiting on Priya | 12/10/26 09:00", note: "waiting on Priya", wakeAt: &thursday},
		{line: "| 2026-12-10 09:00", wakeAt: &thursday},
		{line: "thu 09:00", wakeAt: &thursday},
		{line: "note | not a time", hasError: true},
		{line: "note | 12/01/26 09:00", hasError: true},
	}
	for _, testCase := range cases {
		request, err := ParseParkLine(testCase.line, testNow)
		if testCase.hasError {
			if err == nil {
				t.Errorf("%q: expected an error", testCase.line)
			}
			continue
		}
		if err != nil || request.Note != testCase.note ||
			(request.WakeAt == nil) != (testCase.wakeAt == nil) ||
			(request.WakeAt != nil && !request.WakeAt.Equal(*testCase.wakeAt)) {
			t.Errorf("%q: got %+v, %v", testCase.line, request, err)
		}
	}
}

func TestParkWithNoteAndWake(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Send update", StatusLine: "drafting"})
	wakeAt := testNow.Add(48 * time.Hour)
	if _, err := application.Park(task.ID, ParkRequest{Note: "waiting on numbers", WakeAt: &wakeAt}); err != nil {
		t.Fatal(err)
	}
	parked := loadTask(t, application, task.ID)
	if !parked.Parked || parked.WakeAt == nil || !parked.WakeAt.Equal(wakeAt) ||
		parked.StatusLine != "waiting on numbers" || !parked.LastTouched.Equal(testNow) {
		t.Errorf("parked = %+v", parked)
	}
	if eventNames(t, application, task.ID) != "park" {
		t.Errorf("events = %s", eventNames(t, application, task.ID))
	}
	group, reason := store.Classify(*parked, testNow, 24*time.Hour)
	if group != store.GroupParked || reason != "wakes Mon 00:29" {
		t.Errorf("group = %s, reason = %q", group.Title(), reason)
	}
	if group, _ := store.Classify(*parked, wakeAt, 24*time.Hour); group != store.GroupNeedsYou {
		t.Errorf("at wake time: group = %s", group.Title())
	}
}

func TestParkWithoutNoteUsesLastAgentMessage(t *testing.T) {
	application := newTestApp(t)
	worktree := "/work/repo-retry"
	task := createTask(t, application, store.Task{Title: "Retry logic", Kind: store.KindCode,
		Worktree: &worktree, StatusLine: "old status"})
	if err := application.Store.LinkSession(task.ID, store.SessionLink{
		SessionID: "session-1", Created: testNow.Add(-time.Hour), Worktree: worktree,
	}); err != nil {
		t.Fatal(err)
	}
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("Please review comments 1-3", testNow.Add(-50*time.Minute)),
		claudetest.AgentText("## Gave feedback on comments 1-3, agent fixing\n\nDetails follow.",
			testNow.Add(-40*time.Minute), "end_turn"),
	)
	if _, err := application.Park(task.ID, ParkRequest{}); err != nil {
		t.Fatal(err)
	}
	parked := loadTask(t, application, task.ID)
	if parked.StatusLine != "Gave feedback on comments 1-3, agent fixing" || parked.WakeAt != nil {
		t.Errorf("parked = %+v", parked)
	}
}

func TestParkWithoutNoteFallsBackToLastUserMessage(t *testing.T) {
	application := newTestApp(t)
	worktree := "/work/repo-new"
	task := createTask(t, application, store.Task{Title: "New", Worktree: &worktree})
	_ = application.Store.LinkSession(task.ID, store.SessionLink{SessionID: "session-2",
		Created: testNow, Worktree: worktree})
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-2",
		claudetest.UserPrompt("Investigate flaky checkout test", testNow.Add(-time.Minute)))
	parked, err := application.Park(task.ID, ParkRequest{})
	if err != nil || parked.StatusLine != "Investigate flaky checkout test" {
		t.Errorf("parked = %+v, %v", parked, err)
	}
}

func TestParkWithoutNoteOrSessionKeepsStatus(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Email", StatusLine: "draft ready"})
	parked, err := application.Park(task.ID, ParkRequest{})
	if err != nil || parked.StatusLine != "draft ready" {
		t.Errorf("parked = %+v, %v", parked, err)
	}
}

func TestStatusLineFrom(t *testing.T) {
	long := strings.Repeat("word ", 40)
	cases := map[string]string{
		"Investigation complete.\nDetails.\n\nShould I proceed?": "Should I proceed?",
		"**Done**: fixed the retry loop.\n- touched 2 files":     "Done: fixed the retry loop.",
		"   ": "",
	}
	for input, expected := range cases {
		if actual := StatusLineFrom(input); actual != expected {
			t.Errorf("StatusLineFrom(%q) = %q; want %q", input, actual, expected)
		}
	}
	if actual := []rune(StatusLineFrom(long)); len(actual) != StatusLineLimit {
		t.Errorf("long status has %d characters", len(actual))
	}
}
