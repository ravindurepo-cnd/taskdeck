package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

func TestParseReading(t *testing.T) {
	reading, err := parseReading("```json\n{\"status\": \"CI is green\", \"next_action\": \"Merge the PR\", " +
		"\"whose_move\": \"me\", \"waiting_on\": \"\", \"check_back_minutes\": 0}\n```")
	if err != nil || reading.Status != "CI is green" || reading.WhoseMove != MoveMine ||
		reading.CheckBackMinutes != nil {
		t.Errorf("reading = %+v, err = %v", reading, err)
	}
	for _, bad := range []string{"no json here", `{"whose_move": "someone"}`, `{"status": }`} {
		if _, err := parseReading(bad); err == nil {
			t.Errorf("parseReading(%q) should fail", bad)
		}
	}
}

// finishedTurnApp is a code task whose agent has just ended a turn, with a fake summary model
// that answers reply (or fails with replyErr).
func finishedTurnApp(t *testing.T, reply string, replyErr error) (*App, *store.Task, *[]Notification) {
	t.Helper()
	application := newTestApp(t)
	sent := recordNotifications(application)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	task.Parked = false
	_ = application.Store.Save(task)
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("push it", testNow.Add(-3*time.Minute)),
		claudetest.AgentText("Pushed. CircleCI is ready: release the hold, it takes about 20 minutes.",
			testNow.Add(-time.Minute), "end_turn")))
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if strings.Contains(command.String(), "--model haiku") {
			if !strings.Contains(command.Stdin, "release the hold") || !strings.Contains(command.Stdin, "whose_move") {
				t.Errorf("summary input = %q", command.Stdin)
			}
			return reply, replyErr
		}
		return "", nil
	}
	return application, task, sent
}

func refreshAndWait(t *testing.T, application *App) {
	t.Helper()
	if _, err := application.RefreshHome(context.Background()); err != nil {
		t.Fatal(err)
	}
	application.WaitForSummaries()
}

func TestFinishedTurnReadAsMyMoveFillsNextActionAndAlerts(t *testing.T) {
	application, task, sent := finishedTurnApp(t, `{"status": "CircleCI is ready to release",
		"next_action": "Release the hold in CircleCI", "whose_move": "me", "waiting_on": "", "check_back_minutes": null}`, nil)
	refreshAndWait(t, application)
	updated := loadTask(t, application, task.ID)
	if updated.StatusLine != "CircleCI is ready to release" || updated.NextAction != "Release the hold in CircleCI" ||
		!updated.NeedsMe || updated.AgentState != store.AgentIdle {
		t.Errorf("task = %+v", updated)
	}
	if len(*sent) != 1 || (*sent)[0].Body != "Release the hold in CircleCI" {
		t.Errorf("sent = %+v", *sent)
	}
}

func TestFinishedTurnReadAsWaitingSetsCheckBackWithoutAlert(t *testing.T) {
	application, task, sent := finishedTurnApp(t, `{"status": "Waiting for CircleCI after release",
		"next_action": "", "whose_move": "others", "waiting_on": "CircleCI", "check_back_minutes": 20}`, nil)
	refreshAndWait(t, application)
	updated := loadTask(t, application, task.ID)
	if updated.NeedsMe || updated.WaitingOn != "CircleCI" || updated.WakeAt == nil ||
		!updated.WakeAt.Equal(testNow.Add(20*time.Minute)) {
		t.Errorf("task = %+v", updated)
	}
	if group, reason := store.Classify(*updated, testNow, 24*time.Hour); group != store.GroupInProgress || reason != "back 00:49" {
		t.Errorf("group = %s, reason = %q", group.Title(), reason)
	}
	if len(*sent) != 0 {
		t.Errorf("a waiting task alerted: %+v", *sent)
	}
}

func TestFailedReadingStillAlerts(t *testing.T) {
	application, task, sent := finishedTurnApp(t, "", errors.New("claude -p: timed out"))
	refreshAndWait(t, application)
	if len(*sent) != 1 || !strings.Contains(eventNames(t, application, task.ID), "summary_failed") {
		t.Errorf("sent = %+v, events = %s", *sent, eventNames(t, application, task.ID))
	}
	if updated := loadTask(t, application, task.ID); !updated.NeedsMe || !strings.HasPrefix(updated.StatusLine, "Pushed.") {
		t.Errorf("fallback status not kept: %+v", updated)
	}
}

func TestReadingDoesNotOverwriteAnUpdateMadeMeanwhile(t *testing.T) {
	application := newTestApp(t)
	task := createTask(t, application, store.Task{Title: "Raced"})
	basedOn := task.LastTouched
	if _, err := application.LogUpdate(task.ID, UpdateRequest{Text: "my own words", Turn: TurnOthers}); err != nil {
		t.Fatal(err)
	}
	if _, err := application.applyReading(task.ID, Reading{Status: "model words", WhoseMove: MoveMine}, basedOn, "summary"); err == nil {
		t.Error("a stale reading was applied")
	}
	if updated := loadTask(t, application, task.ID); updated.StatusLine != "my own words" || updated.NeedsMe {
		t.Errorf("task = %+v", updated)
	}
}

func TestAgentMidTurnCountsAsWorking(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	task.Parked = false
	_ = application.Store.Save(task)
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("run the tests", testNow.Add(-2*time.Minute)),
		claudetest.AgentToolUse(testNow.Add(-time.Minute)))
	if _, err := application.Sync(); err != nil {
		t.Fatal(err)
	}
	updated := loadTask(t, application, task.ID)
	chats := chatsOf(t, application, task.ID)
	if group, reason, _ := store.ClassifyWithChats(*updated, chats, testNow, 24*time.Hour); chats[0].State != store.ChatWorking ||
		group != store.GroupInProgress || reason != "agent working" {
		t.Errorf("state = %q, group = %s, reason = %q", chats[0].State, group.Title(), reason)
	}
	application.Now = func() time.Time { return testNow.Add(30 * time.Minute) }
	_, _ = application.Sync()
	if quiet := chatsOf(t, application, task.ID)[0]; quiet.State != store.ChatIdle {
		t.Errorf("a chat quiet for 30 minutes still counts as working: %q", quiet.State)
	}
}
