package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// summaryTimeout bounds one Haiku reading.
const summaryTimeout = 45 * time.Second

// Whose move a reading says it is.
const (
	MoveMine   = "me"
	MoveOthers = "others"
	MoveAgent  = "agent"
)

// Reading is what the AI step understood from a finished agent turn or a typed update.
type Reading struct {
	Status           string `json:"status"`
	NextAction       string `json:"next_action"`
	WhoseMove        string `json:"whose_move"`
	WaitingOn        string `json:"waiting_on"`
	CheckBackMinutes *int   `json:"check_back_minutes"`
	Ambiguous        bool   `json:"ambiguous"`
}

// summaryWork tracks readings running in the background, so a turn is read once; its zero
// value is ready to use.
type summaryWork struct {
	mutex    sync.Mutex
	inFlight map[string]bool
	running  sync.WaitGroup
}

// askHaiku sends input to claude -p with the summary model, from the taskdeck root (no
// project settings, no tools, no saved session) and returns its reply.
func (app *App) askHaiku(ctx context.Context, input string) (string, error) {
	timeoutContext, cancel := context.WithTimeout(ctx, summaryTimeout)
	defer cancel()
	return app.Runner.Run(timeoutContext, runner.Command{
		Dir:   app.Home,
		Stdin: input,
		Name:  app.claudePath(),
		Arguments: []string{"-p", "--model", app.Config.SummaryModel, "--no-session-persistence",
			"--tools", ""},
	})
}

// parseReading takes the JSON object out of a model reply and checks it.
func parseReading(reply string) (Reading, error) {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end <= start {
		return Reading{}, errors.New("the reply had no JSON object")
	}
	var reading Reading
	if err := json.Unmarshal([]byte(reply[start:end+1]), &reading); err != nil {
		return Reading{}, fmt.Errorf("the reply was not valid JSON: %w", err)
	}
	switch reading.WhoseMove {
	case MoveMine, MoveOthers, MoveAgent, "":
	default:
		return Reading{}, fmt.Errorf("unknown whose_move %q", reading.WhoseMove)
	}
	reading.Status = StatusLineFrom(reading.Status)
	reading.NextAction = StatusLineFrom(reading.NextAction)
	reading.WaitingOn = strings.TrimSpace(reading.WaitingOn)
	if reading.CheckBackMinutes != nil && *reading.CheckBackMinutes <= 0 {
		reading.CheckBackMinutes = nil
	}
	return reading, nil
}

// promptWithPreferences is a prompt file followed by preferences.md, when it says anything.
func (app *App) promptWithPreferences(name, fallback string) string {
	prompt := strings.TrimSpace(config.ReadPrompt(app.Home, name, fallback))
	preferences := strings.TrimSpace(config.ReadPrompt(app.Home, "preferences.md", ""))
	if preferences != "" && !strings.HasPrefix(preferences, config.PreferencesPlaceholderPrefix) {
		prompt += "\n\nThe user's preferences:\n" + preferences
	}
	return prompt
}

// ReadFinishedTurn asks the summary model what the end of the task's chat means: status,
// next action, whose move it is, what it waits on and when to check back.
func (app *App) ReadFinishedTurn(ctx context.Context, task store.Task) (Reading, error) {
	session, ok := app.currentSession(task)
	if !ok || !session.hasTranscript {
		return Reading{}, errors.New("no chat to read")
	}
	lines, err := claude.Tail(session.transcriptPath, briefTranscriptLines)
	if err != nil {
		return Reading{}, err
	}
	input := strings.Join([]string{
		app.promptWithPreferences("summary.md", config.DefaultSummaryPrompt),
		fmt.Sprintf("Task: %s (%s)\nCurrent next action: %s", task.Title, task.Kind, valueOr(task.NextAction, "-")),
		"End of the chat, oldest first:\n" + strings.Join(lines, "\n"),
	}, "\n\n") + "\n"
	reply, err := app.askHaiku(ctx, input)
	if err != nil {
		return Reading{}, err
	}
	return parseReading(reply)
}

// applyReading writes a reading onto the task, unless the task changed after basedOn (the
// user updated it meanwhile, which wins). "mine" makes it the user's move; "others" keeps it
// in progress, with a check-back time when the reading has one; "agent" means still working.
func (app *App) applyReading(taskID string, reading Reading, basedOn time.Time, event string) (*store.Task, error) {
	task, err := app.Store.Load(taskID)
	if err != nil {
		return nil, err
	}
	if task.LastTouched.After(basedOn) {
		return task, errors.New("the task changed while it was being read")
	}
	if reading.Status != "" {
		task.StatusLine = reading.Status
	}
	if reading.NextAction != "" || reading.WhoseMove == MoveMine {
		task.NextAction = reading.NextAction
	}
	switch reading.WhoseMove {
	case MoveMine:
		task.NeedsMe, task.WaitingOn, task.WakeAt = true, "", nil
	case MoveOthers:
		task.NeedsMe, task.WaitingOn = false, reading.WaitingOn
		if reading.CheckBackMinutes != nil {
			checkBack := app.Now().Add(time.Duration(*reading.CheckBackMinutes) * time.Minute)
			task.WakeAt = &checkBack
		}
	case MoveAgent:
		task.NeedsMe = false
	}
	task.Parked = false
	if err := app.Store.Save(task); err != nil {
		return nil, err
	}
	details := map[string]any{"status": task.StatusLine, "next_action": task.NextAction,
		"whose_move": reading.WhoseMove, "waiting_on": task.WaitingOn}
	if task.WakeAt != nil {
		details["check_back"] = task.WakeAt.Format(time.RFC3339)
	}
	app.logEvent(task.ID, event, details)
	return task, nil
}

// summarizeTurnsInBackground reads each finished turn off the refresh path, applies it and
// then alerts the user if it is their move. If the reading fails, the plain alert goes out.
func (app *App) summarizeTurnsInBackground(ctx context.Context, finished []ChatTurn) {
	for _, turn := range finished {
		task := turn.Task
		key := task.ID + "/" + turn.Chat.ID + "@" + turn.Chat.ReadingBasedOn.UTC().Format(time.RFC3339Nano)
		app.summaryJobs.mutex.Lock()
		if app.summaryJobs.inFlight == nil {
			app.summaryJobs.inFlight = map[string]bool{}
		}
		if app.summaryJobs.inFlight[key] {
			app.summaryJobs.mutex.Unlock()
			continue
		}
		app.summaryJobs.inFlight[key] = true
		app.summaryJobs.mutex.Unlock()
		app.summaryJobs.running.Add(1)
		go func(turn ChatTurn) {
			defer app.summaryJobs.running.Done()
			app.summarizeTurn(ctx, turn)
		}(turn)
	}
}

func (app *App) summarizeTurn(ctx context.Context, turn ChatTurn) {
	task := turn.Task
	reading, err := app.ReadFinishedTurn(ctx, task)
	if err == nil {
		updated, applyErr := app.applyReading(task.ID, reading, task.LastTouched, "summary")
		if applyErr == nil {
			task = *updated
		}
		err = applyErr
	}
	if err != nil {
		app.logEvent(task.ID, "summary_failed", map[string]any{"error": err.Error()})
	}
	if app.Config.NotificationsEnabled() && (err != nil || task.NeedsMe) {
		turn.Task = task
		app.sendNotifications(ctx, []Notification{app.waitingNotification(turn)})
	}
}

// Summarize reads the task's chat now and applies what it says, whatever the task's state.
func (app *App) Summarize(ctx context.Context, id string) (*store.Task, Reading, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return nil, Reading{}, err
	}
	reading, err := app.ReadFinishedTurn(ctx, *task)
	if err != nil {
		return nil, Reading{}, err
	}
	updated, err := app.applyReading(task.ID, reading, task.LastTouched, "summary")
	return updated, reading, err
}

// WaitForSummaries blocks until background readings are done (tests and shutdown).
func (app *App) WaitForSummaries() {
	app.summaryJobs.running.Wait()
}

// waitingNotification is the "your move" alert for a chat's finished turn; its key names the
// chat and the turn, so each turn alerts once. The chat's name is added when its task has
// several live chats.
func (app *App) waitingNotification(turn ChatTurn) Notification {
	body := valueOr(turn.Chat.NextAction, turn.Task.NextAction)
	if body == "" {
		body = valueOr(valueOr(turn.Chat.StatusLine, turn.Task.StatusLine), "The agent finished and is waiting for you.")
	}
	subtitle := turn.Task.Title + ": your move"
	if chats, err := app.Store.LoadChats(turn.Task.ID); err == nil && len(store.LiveChats(chats)) >= 2 {
		subtitle += " (" + turn.Chat.Name + ")"
	}
	return Notification{
		Key:      turn.Task.ID + ":" + turn.Chat.ID + ":waiting:" + turn.Chat.LastActivity.UTC().Format(time.RFC3339Nano),
		Subtitle: subtitle,
		Body:     body,
	}
}
