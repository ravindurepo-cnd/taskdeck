package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// taskWithPrompts is a code task whose session has count prompts typed after its brief.
func taskWithPrompts(t *testing.T, application *App, count int) *store.Task {
	t.Helper()
	task, worktree := codeTaskWithSession(t, application, "session-1")
	briefTime := testNow.Add(-3 * time.Hour)
	if err := os.WriteFile(application.Store.BriefPath(task.ID), []byte("Goal: old brief\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(application.Store.BriefPath(task.ID), briefTime, briefTime); err != nil {
		t.Fatal(err)
	}
	entries := []claudetest.Entry{claudetest.UserPrompt("before the brief", briefTime.Add(-time.Hour))}
	for index := 0; index < count; index++ {
		moment := briefTime.Add(time.Duration(index+1) * time.Minute)
		entries = append(entries, claudetest.UserPrompt("prompt", moment),
			claudetest.AgentText("answer", moment, "end_turn"))
	}
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1", entries...)
	return task
}

func TestBriefDueAfterEnoughTurns(t *testing.T) {
	application := newTestApp(t)
	due := taskWithPrompts(t, application, 5)
	notYet := taskWithPrompts(t, application, 4)
	if !application.BriefDue(*due, testNow) {
		t.Error("5 prompts since the brief should make it due")
	}
	if application.BriefDue(*notYet, testNow) {
		t.Error("4 prompts since the brief should not make it due")
	}
	if application.BriefDue(*due, testNow.Add(-4*time.Hour)) {
		t.Error("a brief newer than the park should not be rewritten")
	}
}

func TestParkSpawnsBriefOnlyWhenDue(t *testing.T) {
	application := newTestApp(t)
	var spawned []string
	application.SpawnBrief = func(id string) error { spawned = append(spawned, id); return nil }
	due := taskWithPrompts(t, application, 5)
	notYet := taskWithPrompts(t, application, 1)
	if _, err := application.Park(due.ID, ParkRequest{Note: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := application.Park(notYet.ID, ParkRequest{Note: "x"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(spawned, ",") != due.ID {
		t.Errorf("spawned = %v; want only %s", spawned, due.ID)
	}
}

func TestWriteBriefRunsClaude(t *testing.T) {
	application := newTestApp(t)
	task := taskWithPrompts(t, application, 2)
	_ = application.Store.Log(task.ID, testNow, "park", map[string]any{"status": "waiting on review"})
	fake := fakeRunnerOf(application)
	fake.Respond = func(command runner.Command) (string, error) {
		return "```markdown\nGoal: stop double retries\nDone: found the loop\n```\n", nil
	}
	if err := application.WriteBrief(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	brief, _ := os.ReadFile(application.Store.BriefPath(task.ID))
	if string(brief) != "Goal: stop double retries\nDone: found the loop\n" {
		t.Errorf("brief.md = %q", brief)
	}
	command := fake.Commands()[0]
	if command.String() != "/usr/local/bin/claude -p --no-session-persistence --tools" ||
		command.Dir != application.Store.Dir(task.ID) {
		t.Errorf("command = %q in %s", command.Arguments, command.Dir)
	}
	for _, expected := range []string{
		"Write a brief of at most 12 lines", "Goal: old brief", "12/05/26 00:29 waiting on review",
		"user: prompt", "assistant: answer", "Task: Retry logic (code)",
	} {
		if !strings.Contains(command.Stdin, expected) {
			t.Errorf("brief input lacks %q:\n%s", expected, command.Stdin)
		}
	}
	if !strings.HasSuffix(eventNames(t, application, task.ID), "brief") {
		t.Errorf("events = %s", eventNames(t, application, task.ID))
	}
}

func TestWriteBriefFailureKeepsOldBrief(t *testing.T) {
	application := newTestApp(t)
	task := taskWithPrompts(t, application, 1)
	fakeRunnerOf(application).Respond = func(runner.Command) (string, error) {
		return "", errors.New("claude -p: timed out")
	}
	if err := application.WriteBrief(context.Background(), task.ID); err == nil {
		t.Fatal("expected an error")
	}
	brief, _ := os.ReadFile(application.Store.BriefPath(task.ID))
	events, _ := application.Store.Events(task.ID)
	last := events[len(events)-1]
	if string(brief) != "Goal: old brief\n" || last.Name != "brief_failed" ||
		last.Details["error"] != "claude -p: timed out" {
		t.Errorf("brief = %q, last event = %+v", brief, last)
	}
}

func TestCleanBriefCapsLength(t *testing.T) {
	long := strings.Repeat("line\n", 30)
	if lines := strings.Count(cleanBrief(long), "\n") + 1; lines != briefLineLimit {
		t.Errorf("cleanBrief kept %d lines", lines)
	}
}
