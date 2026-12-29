package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 5, 0, 29, 0, 0, time.FixedZone("IST", 5*3600+1800))

const day = 24 * time.Hour

func taskTouched(id string, ago time.Duration) Task {
	return Task{ID: id, Title: id, Kind: KindOther, Priority: DefaultPriority,
		LastTouched: now.Add(-ago)}
}

func idsOf(section Section) []string {
	var ids []string
	for _, ranked := range section.Tasks {
		ids = append(ids, ranked.Task.ID)
	}
	return ids
}

func assertIDs(t *testing.T, section Section, expected ...string) {
	t.Helper()
	if strings.Join(idsOf(section), ",") != strings.Join(expected, ",") {
		t.Errorf("%s = %v; want %v", section.Group.Title(), idsOf(section), expected)
	}
}

func TestRankNeedsMeFirst(t *testing.T) {
	plain := taskTouched("plain", time.Hour)
	waiting := taskTouched("waiting", time.Minute)
	waiting.NeedsMe = true
	sections := Rank([]Task{plain, waiting}, now, day)
	assertIDs(t, sections[GroupNeedsYou], "waiting")
	assertIDs(t, sections[GroupInProgress], "plain")
	if sections[GroupNeedsYou].Tasks[0].Reason != "waiting on you" {
		t.Errorf("reason = %q", sections[GroupNeedsYou].Tasks[0].Reason)
	}
}

func TestRankAgedTaskAboveNormal(t *testing.T) {
	fresh := taskTouched("fresh", time.Hour)
	aged := taskTouched("aged", 2*day+time.Hour)
	sections := Rank([]Task{fresh, aged}, now, day)
	assertIDs(t, sections[GroupNeedsYou], "aged")
	assertIDs(t, sections[GroupInProgress], "fresh")
	if sections[GroupNeedsYou].Tasks[0].Reason != "untouched 2d" {
		t.Errorf("reason = %q", sections[GroupNeedsYou].Tasks[0].Reason)
	}
}

func TestRankHonoursPerTaskStaleAfter(t *testing.T) {
	patient := taskTouched("patient", 2*day)
	patient.StaleAfter = "72h"
	sections := Rank([]Task{patient}, now, day)
	assertIDs(t, sections[GroupInProgress], "patient")
}

func TestRankParkedAtBottom(t *testing.T) {
	parked := taskTouched("parked", 10*day)
	parked.Parked = true
	parked.NeedsMe = true
	active := taskTouched("active", time.Minute)
	sections := Rank([]Task{parked, active}, now, day)
	assertIDs(t, sections[GroupNeedsYou])
	assertIDs(t, sections[GroupInProgress], "active")
	assertIDs(t, sections[GroupParked], "parked")
}

func TestRankWakeTimes(t *testing.T) {
	nextThursday := time.Date(2026, 12, 10, 9, 0, 0, 0, now.Location())
	earlierToday := now.Add(-time.Minute)
	sleeping := taskTouched("sleeping", time.Hour)
	sleeping.Parked = true
	sleeping.WakeAt = &nextThursday
	woken := taskTouched("woken", 5*day)
	woken.Parked = true
	woken.WakeAt = &earlierToday
	indefinite := taskTouched("indefinite", 30*day)
	indefinite.Parked = true
	reminder := taskTouched("reminder", time.Hour)
	reminder.WakeAt = &earlierToday
	sections := Rank([]Task{sleeping, woken, indefinite, reminder}, now, day)
	assertIDs(t, sections[GroupNeedsYou], "woken", "reminder")
	assertIDs(t, sections[GroupParked], "indefinite", "sleeping")
	reasons := map[string]string{}
	for _, section := range sections {
		for _, ranked := range section.Tasks {
			reasons[ranked.Task.ID] = ranked.Reason
		}
	}
	expected := map[string]string{
		"sleeping":   "wakes Thu 09:00",
		"woken":      "woke Sat 00:28",
		"indefinite": "parked",
		"reminder":   "time to check back",
	}
	for id, reason := range expected {
		if reasons[id] != reason {
			t.Errorf("%s reason = %q; want %q", id, reasons[id], reason)
		}
	}
}

func TestRankWakeAtCrossesIntoNeedsYou(t *testing.T) {
	wakeAt := now.Add(time.Hour)
	parked := taskTouched("parked", time.Hour)
	parked.Parked = true
	parked.WakeAt = &wakeAt
	if group, _ := Classify(parked, now, day); group != GroupParked {
		t.Errorf("before wake: group = %s", group.Title())
	}
	if group, _ := Classify(parked, wakeAt, day); group != GroupNeedsYou {
		t.Errorf("at wake: group = %s", group.Title())
	}
}

func TestRankDropsDoneTasks(t *testing.T) {
	finished := taskTouched("finished", time.Minute)
	finished.Done = true
	for _, section := range Rank([]Task{finished}, now, day) {
		assertIDs(t, section)
	}
}

func TestSortWithinGroup(t *testing.T) {
	soon := now.Add(day)
	later := now.Add(3 * day)
	dueLater := taskTouched("due-later", time.Hour)
	dueLater.Due = &later
	dueSoon := taskTouched("due-soon", time.Hour)
	dueSoon.Due = &soon
	urgent := taskTouched("priority-1", time.Hour)
	urgent.Priority = 1
	oldest := taskTouched("oldest", 3*time.Hour)
	newest := taskTouched("newest", 2*time.Minute)
	waiting := taskTouched("needs-me", time.Minute)
	waiting.NeedsMe = true
	waiting.StaleAfter = "1h"
	makeStale := func(task Task) Task { task.StaleAfter = "1m"; return task }
	tasks := []Task{
		makeStale(newest), makeStale(oldest), makeStale(urgent),
		makeStale(dueLater), makeStale(dueSoon), waiting,
	}
	sections := Rank(tasks, now, day)
	assertIDs(t, sections[GroupNeedsYou],
		"needs-me", "due-soon", "due-later", "priority-1", "oldest", "newest")
}

func TestFilterMatchesTitleAndNextAction(t *testing.T) {
	review := taskTouched("review", time.Minute)
	review.Title = "PR 42 comments"
	email := taskTouched("email", time.Minute)
	email.NextAction = "send before 17:00"
	sections := Filter(Rank([]Task{review, email}, now, day), "SEND")
	assertIDs(t, sections[GroupInProgress], "email")
}

func TestCreateSaveLoadRoundTrip(t *testing.T) {
	taskStore := New(t.TempDir())
	first := &Task{Title: "Send update", Kind: KindEmail, StaleAfter: "24h"}
	second := &Task{Title: "Same millisecond", Kind: KindOther}
	if err := taskStore.Create(first, now); err != nil {
		t.Fatal(err)
	}
	if err := taskStore.Create(second, now); err != nil {
		t.Fatal(err)
	}
	if first.ID != "20261205-002900.000" || second.ID != "20261205-002900.001" {
		t.Fatalf("ids = %s, %s", first.ID, second.ID)
	}
	loaded, err := taskStore.Load(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Title != "Send update" || loaded.Priority != DefaultPriority ||
		!loaded.LastTouched.Equal(now) {
		t.Errorf("loaded = %+v", loaded)
	}
	if _, err := os.Stat(filepath.Join(taskStore.Dir(first.ID), "task.json.tmp")); err == nil {
		t.Error("temporary file left behind")
	}
	if _, err := os.Stat(filepath.Join(taskStore.Dir(first.ID), "sessions")); err != nil {
		t.Error("sessions folder missing")
	}
}

func TestListShowsBrokenTasks(t *testing.T) {
	taskStore := New(t.TempDir())
	good := &Task{Title: "Good", Kind: KindOther}
	if err := taskStore.Create(good, now); err != nil {
		t.Fatal(err)
	}
	corrupt := filepath.Join(taskStore.TasksDir(), "20261101-101010.000")
	if err := os.MkdirAll(corrupt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corrupt, "task.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(taskStore.TasksDir(), "20261102-101010.000")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	tasks, broken, err := taskStore.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Title != "Good" {
		t.Errorf("tasks = %+v", tasks)
	}
	if len(broken) != 2 || !strings.HasPrefix(broken[0].Reason, "task.json unreadable") ||
		broken[1].Reason != "task.json missing" {
		t.Errorf("broken = %+v", broken)
	}
}

func TestResolvePrefix(t *testing.T) {
	taskStore := New(t.TempDir())
	first := &Task{Title: "First"}
	second := &Task{Title: "Second"}
	_ = taskStore.Create(first, now)
	_ = taskStore.Create(second, now.Add(time.Hour))
	if id, err := taskStore.Resolve("20261205-01"); err != nil || id != second.ID {
		t.Errorf("Resolve = %q, %v", id, err)
	}
	if _, err := taskStore.Resolve("20261205"); err == nil {
		t.Error("ambiguous prefix should fail")
	}
	if _, err := taskStore.Resolve("../etc"); err == nil {
		t.Error("path-like id should fail")
	}
}

func TestEventsRoundTrip(t *testing.T) {
	taskStore := New(t.TempDir())
	task := &Task{Title: "Logged"}
	_ = taskStore.Create(task, now)
	if err := taskStore.Log(task.ID, now, "park", map[string]any{"status": "parked"}); err != nil {
		t.Fatal(err)
	}
	events, err := taskStore.Events(task.ID)
	if err != nil || len(events) != 1 || events[0].Name != "park" ||
		events[0].Details["status"] != "parked" {
		t.Errorf("events = %+v, %v", events, err)
	}
}

func TestInProgressReasonsAreHonest(t *testing.T) {
	worktree := "/work/repo"
	checkBack := now.Add(13 * time.Minute)
	base := Task{ID: "x", Kind: KindCode, Worktree: &worktree, LastTouched: now.Add(-4 * time.Minute)}
	working, idle, waiting, timed := base, base, base, base
	working.AgentState = AgentWorking
	idle.AgentState = AgentIdle
	waiting.AgentState, waiting.WaitingOn = AgentIdle, "CircleCI"
	timed.AgentState, timed.WaitingOn, timed.WakeAt = AgentIdle, "CircleCI", &checkBack
	cases := map[string]Task{
		"agent working":       working,
		"updated 4m ago":      idle,
		"waiting on CircleCI": waiting,
		"back 00:42":          timed,
	}
	for expected, task := range cases {
		if group, reason := Classify(task, now, day); group != GroupInProgress || reason != expected {
			t.Errorf("%s: group %s, reason %q", expected, group.Title(), reason)
		}
	}
	if group, reason := Classify(timed, checkBack, day); group != GroupNeedsYou || reason != "time to check back" {
		t.Errorf("at check-back time: %s, %q", group.Title(), reason)
	}
}

// A sync that read the task before done archived it must not bring its folder back:
// a folder without task.json shows up as a broken task.
func TestWritesAfterArchiveDoNotRecreateTheTask(t *testing.T) {
	taskStore := New(t.TempDir())
	task := &Task{Title: "Finished"}
	if err := taskStore.Create(task, now); err != nil {
		t.Fatal(err)
	}
	if err := taskStore.Archive(task.ID); err != nil {
		t.Fatal(err)
	}
	link := SessionLink{SessionID: "436b1129-1c98-4367-b061-0b742a0e8d1a", Created: now, Worktree: "/work"}
	if err := taskStore.LinkSession(task.ID, link); err == nil {
		t.Error("LinkSession on an archived task should fail")
	}
	if err := taskStore.Log(task.ID, now, "link_session", nil); err == nil {
		t.Error("Log on an archived task should fail")
	}
	if _, err := os.Stat(taskStore.Dir(task.ID)); err == nil {
		t.Error("archived task's folder was recreated under tasks/")
	}
}
