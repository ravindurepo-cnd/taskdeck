package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"taskdeck/internal/config"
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

// UpdateRequest is an update to record; Status overrides the status line taken from Text.
type UpdateRequest struct {
	Text       string
	Status     string
	NextAction *string
	Turn       Turn
	WaitingOn  string
	CheckBack  *time.Time
}

// LogUpdate records what happened on a task and re-ranks it by plain rules: "mine" puts it
// in NEEDS YOU NOW, "waiting on others" keeps it in IN PROGRESS, and a check-back time brings
// it back to NEEDS YOU NOW at that time. An update unparks the task and counts as touching it.
func (app *App) LogUpdate(id string, request UpdateRequest) (*store.Task, error) {
	text := strings.TrimSpace(request.Text)
	if text == "" {
		return nil, errors.New("say what happened")
	}
	now := app.Now()
	task, err := app.Store.UpdateTask(id, func(task *store.Task) error {
		task.StatusLine = StatusLineFrom(valueOr(request.Status, text))
		if request.NextAction != nil {
			task.NextAction = strings.TrimSpace(*request.NextAction)
		}
		switch request.Turn {
		case TurnMine:
			task.NeedsMe, task.WaitingOn = true, ""
		case TurnOthers:
			task.NeedsMe, task.WaitingOn = false, strings.TrimSpace(request.WaitingOn)
		}
		task.Parked = false
		task.WakeAt = request.CheckBack
		task.LastTouched = now
		task.StatusAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}
	if request.Turn == TurnOthers || request.CheckBack != nil {
		app.clearOnlyChatsNeed(id, now)
	}
	details := map[string]any{"status": task.StatusLine, "text": text, "turn": string(request.Turn),
		"waiting_on": task.WaitingOn}
	if request.CheckBack != nil {
		details["check_back"] = request.CheckBack.Format(time.RFC3339)
	}
	app.logEvent(task.ID, "update", details)
	return task, nil
}

// clearOnlyChatsNeed clears the need of a task's one live chat, when the person's update says
// the move is someone else's; with several chats, each keeps its own row and its own need.
func (app *App) clearOnlyChatsNeed(taskID string, now time.Time) {
	chats, err := app.loadChats(taskID)
	if live := store.LiveChats(chats); err == nil && len(live) == 1 && store.ChatNeedsPerson(live[0], now) {
		_, _ = app.changeChat(taskID, live[0].ID, func(chat *store.Chat) error {
			clearChatNeed(chat, now)
			return nil
		})
	}
}

// DescribeUpdate is the one-line confirmation shown after an update.
func DescribeUpdate(task store.Task, now time.Time) string {
	waitingOn := valueOr(task.WaitingOn, "others")
	switch {
	case task.WakeAt != nil && !task.NeedsMe:
		return "updated " + task.Title + "; waiting on " + waitingOn + ", check back " +
			timeutil.FormatCheckBack(*task.WakeAt, now)
	case task.WakeAt != nil:
		return "updated " + task.Title + "; your move, back on the list " + timeutil.FormatCheckBack(*task.WakeAt, now)
	case task.NeedsMe:
		return "updated " + task.Title + "; your move"
	default:
		return "updated " + task.Title + "; waiting on " + waitingOn
	}
}

// DescribeUpdateOutcome is the confirmation shown after an update typed in words: what was
// understood, or that only the note was kept.
func DescribeUpdateOutcome(outcome UpdateOutcome, now time.Time) string {
	if !outcome.Understood {
		return "saved your note on " + outcome.Task.Title + "; it did not say whose move it is, so its place " +
			"in the list stayed the same"
	}
	text := "got it: " + strings.TrimPrefix(DescribeUpdate(*outcome.Task, now), "updated "+outcome.Task.Title+"; ")
	if outcome.Reading.NextAction != "" {
		text += " · next: " + outcome.Reading.NextAction
	}
	return text
}

// UpdateOutcome is what UpdateFromWords recorded and whether it understood the words.
type UpdateOutcome struct {
	Task       *store.Task
	Understood bool
	Reading    Reading
}

// UpdateFromWords records an update typed in plain words. The summary model (or, when it is
// off or fails, a few fixed patterns) reads it into a status, whose move it is, what it waits
// on, a check-back time and a next action; when the words are ambiguous the note is kept as
// typed and the task's place in the list does not change.
func (app *App) UpdateFromWords(ctx context.Context, id, text string) (UpdateOutcome, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return UpdateOutcome{}, errors.New("say what happened")
	}
	task, err := app.Store.Load(id)
	if err != nil {
		return UpdateOutcome{}, err
	}
	reading, readErr := app.readUpdate(ctx, *task, text)
	understood := readErr == nil && !reading.Ambiguous && reading.WhoseMove != ""
	request := UpdateRequest{Text: text}
	if readErr == nil && !reading.Ambiguous {
		request = app.requestFromReading(text, reading)
	}
	updated, err := app.LogUpdate(id, request)
	return UpdateOutcome{Task: updated, Understood: understood, Reading: reading}, err
}

func (app *App) readUpdate(ctx context.Context, task store.Task, text string) (Reading, error) {
	if app.Config.AutoSummaryEnabled() {
		if reading, err := app.InterpretUpdate(ctx, task, text); err == nil {
			return reading, nil
		}
	}
	return readUpdateByRules(text), nil
}

// InterpretUpdate asks the summary model what a typed update means.
func (app *App) InterpretUpdate(ctx context.Context, task store.Task, text string) (Reading, error) {
	input := strings.Join([]string{
		app.promptWithPreferences("update.md", config.DefaultUpdatePrompt),
		fmt.Sprintf("Now: %s\nTask: %s (%s)\nCurrent status: %s\nCurrent next action: %s",
			app.Now().Format("Mon 01/02/06 15:04"), task.Title, task.Kind, valueOr(task.StatusLine, "-"),
			valueOr(task.NextAction, "-")),
		"The update: " + text,
	}, "\n\n") + "\n"
	reply, err := app.askHaiku(ctx, input)
	if err != nil {
		return Reading{}, err
	}
	return parseReading(reply)
}

func (app *App) requestFromReading(text string, reading Reading) UpdateRequest {
	request := UpdateRequest{Text: text, Status: reading.Status, WaitingOn: reading.WaitingOn}
	switch reading.WhoseMove {
	case MoveMine:
		request.Turn = TurnMine
	case MoveOthers, MoveAgent:
		request.Turn = TurnOthers
	}
	if reading.NextAction != "" {
		next := reading.NextAction
		request.NextAction = &next
	}
	if reading.CheckBackMinutes != nil {
		checkBack := app.Now().Add(time.Duration(*reading.CheckBackMinutes) * time.Minute)
		request.CheckBack = &checkBack
	}
	return request
}

var (
	checkBackPattern = regexp.MustCompile(`(?i)\bin\s+(\d+)\s*(m|min|mins|minutes?|h|hrs?|hours?)\b`)
	waitingPattern   = regexp.MustCompile(`(?i)\bwait(?:ing)?\s+(?:on|for)\s+([^,.;]+)`)
)

// readUpdateByRules understands the common phrasings without a model: "waiting on X" and
// "check in 15 min". Anything else is ambiguous.
func readUpdateByRules(text string) Reading {
	reading := Reading{Status: text, Ambiguous: true}
	if match := waitingPattern.FindStringSubmatch(text); match != nil {
		reading.WhoseMove, reading.Ambiguous = MoveOthers, false
		reading.WaitingOn = StatusLineFrom(strings.TrimSpace(checkBackPattern.ReplaceAllString(match[1], "")))
	}
	if match := checkBackPattern.FindStringSubmatch(text); match != nil {
		amount, _ := strconv.Atoi(match[1])
		if strings.HasPrefix(strings.ToLower(match[2]), "h") {
			amount *= 60
		}
		reading.CheckBackMinutes = &amount
		if reading.WhoseMove == "" {
			reading.WhoseMove = MoveOthers
		}
		reading.Ambiguous = false
	}
	return reading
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
		task.StatusAt = app.Now()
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
