package app

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"taskdeck/internal/store"
	"taskdeck/internal/timeutil"
)

// Turn says whose move a task is after an update.
type Turn string

// Turns an update can record; TurnUnchanged keeps the needs-me flag as it is.
const (
	TurnUnchanged Turn = ""
	TurnMine      Turn = "mine"
	TurnOthers    Turn = "others"
)

// UpdateRequest is what the user typed into Update.
type UpdateRequest struct {
	Text       string
	NextAction *string
	Turn       Turn
	CheckBack  *time.Time
}

// LogUpdate records what happened on a task and re-ranks it by plain rules: "mine" puts it
// in NEEDS YOU NOW, "waiting on others" keeps it in IN PROGRESS until it goes stale, and a
// check-back time parks it until then. Every update counts as touching the task.
func (app *App) LogUpdate(id string, request UpdateRequest) (*store.Task, error) {
	text := strings.TrimSpace(request.Text)
	if text == "" {
		return nil, errors.New("say what happened")
	}
	task, err := app.Store.Load(id)
	if err != nil {
		return nil, err
	}
	task.StatusLine = StatusLineFrom(text)
	if request.NextAction != nil {
		task.NextAction = strings.TrimSpace(*request.NextAction)
	}
	switch request.Turn {
	case TurnMine:
		task.NeedsMe = true
	case TurnOthers:
		task.NeedsMe = false
	}
	task.Parked = request.CheckBack != nil
	task.WakeAt = request.CheckBack
	task.LastTouched = app.Now()
	if err := app.Store.Save(task); err != nil {
		return nil, err
	}
	details := map[string]any{"status": task.StatusLine, "text": text, "turn": string(request.Turn)}
	if request.CheckBack != nil {
		details["check_back"] = request.CheckBack.Format(time.RFC3339)
	}
	app.logEvent(task.ID, "update", details)
	return task, nil
}

// DescribeUpdate is the one-line confirmation shown after an update.
func DescribeUpdate(task store.Task, now time.Time) string {
	switch {
	case task.Parked && task.WakeAt != nil:
		return "updated " + task.Title + "; check back " + timeutil.FormatWhen(*task.WakeAt, now)
	case task.NeedsMe:
		return "updated " + task.Title + "; your move"
	default:
		return "updated " + task.Title + "; waiting on others"
	}
}

// EditRequest changes a task's own fields; nil or zero fields stay as they are.
type EditRequest struct {
	Title      *string
	NextAction *string
	Due        *time.Time
	ClearDue   bool
	Priority   int
}

// EditTask changes title, next action, due date or priority.
func (app *App) EditTask(id string, request EditRequest) (*store.Task, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return nil, err
	}
	changed := map[string]any{}
	if request.Title != nil {
		title := strings.TrimSpace(*request.Title)
		if title == "" {
			return nil, errors.New("a task needs a title")
		}
		task.Title, changed["title"] = title, title
	}
	if request.NextAction != nil {
		task.NextAction = strings.TrimSpace(*request.NextAction)
		changed["next_action"] = task.NextAction
	}
	if request.ClearDue {
		task.Due, changed["due"] = nil, ""
	} else if request.Due != nil {
		task.Due, changed["due"] = request.Due, request.Due.Format(time.RFC3339)
	}
	if request.Priority != 0 {
		if request.Priority < 1 {
			return nil, fmt.Errorf("priority must be 1 or more, 1 being the highest")
		}
		task.Priority, changed["priority"] = request.Priority, request.Priority
	}
	if len(changed) == 0 {
		return task, nil
	}
	task.LastTouched = app.Now()
	if err := app.Store.Save(task); err != nil {
		return nil, err
	}
	app.logEvent(task.ID, "edit", changed)
	return task, nil
}

// BriefText is the task's brief.md, or "" when it has none.
func (app *App) BriefText(id string) string {
	data, err := os.ReadFile(app.Store.BriefPath(id))
	if err != nil {
		return ""
	}
	return string(data)
}

// Activity is one line of a task card's Recent list.
type Activity struct {
	Time time.Time
	Text string
}

// RecentActivity lists the latest things that happened to a task, newest first: updates,
// park notes and agent status changes from events.log.
func (app *App) RecentActivity(id string, limit int) []Activity {
	events, _ := app.Store.Events(id)
	var activities []Activity
	for index := len(events) - 1; index >= 0 && len(activities) < limit; index-- {
		if text := describeEvent(events[index]); text != "" {
			activities = append(activities, Activity{Time: events[index].Time, Text: text})
		}
	}
	return activities
}

func describeEvent(event store.Event) string {
	status, _ := event.Details["status"].(string)
	switch event.Name {
	case "update":
		if text, ok := event.Details["text"].(string); ok && text != "" {
			return text
		}
		return status
	case "park":
		if status == "" {
			return "Parked"
		}
		return "Parked: " + status
	case "sync":
		if status == "" {
			return ""
		}
		return "Agent: " + status
	case "add":
		return "Added"
	case "adopted":
		return "Adopted from an existing worktree"
	}
	return ""
}
