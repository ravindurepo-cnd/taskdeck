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
	slots    chan struct{}
}

// readingsAtOnce is how many readings run at the same time; the rest wait their turn.
const readingsAtOnce = 2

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

// ReadFinishedTurn asks the summary model what the end of one chat means: status, next
// action, whose move it is, what it waits on and when to check back.
func (app *App) ReadFinishedTurn(ctx context.Context, task store.Task, chat store.Chat) (Reading, error) {
	session := app.describeSession(task, linkFromChat(chat))
	if !session.hasTranscript {
		return Reading{}, errors.New("no chat to read")
	}
	lines, err := claude.Tail(session.transcriptPath, briefTranscriptLines)
	if err != nil {
		return Reading{}, err
	}
	input := strings.Join([]string{
		app.promptWithPreferences("summary.md", config.DefaultSummaryPrompt),
		fmt.Sprintf("Task: %s (%s)\nChat: %s\nCurrent next action: %s", task.Title, task.Kind, chat.Name,
			valueOr(valueOr(chat.NextAction, task.NextAction), "-")),
		"End of the chat, oldest first:\n" + strings.Join(lines, "\n"),
	}, "\n\n") + "\n"
	reply, err := app.askHaiku(ctx, input)
	if err != nil {
		return Reading{}, err
	}
	return parseReading(reply)
}

// applyChatReading writes a reading onto its chat, unless the chat moved on after basedOn (a
// newer turn finished meanwhile). "me" makes it the person's move; "others" records what it
// waits on and its own check-back time; "agent" means the agent carries on.
func (app *App) applyChatReading(taskID, chatID string, reading Reading, basedOn time.Time, event string) (store.Task, store.Chat, error) {
	newly := false
	chat, err := app.changeChat(taskID, chatID, func(chat *store.Chat) error {
		if chat.ReadingBasedOn.After(basedOn) {
			return errors.New("the chat moved on while it was being read")
		}
		if reading.Status != "" {
			chat.StatusLine = reading.Status
		}
		if reading.NextAction != "" || reading.WhoseMove == MoveMine {
			chat.NextAction = reading.NextAction
		}
		chat.WhoseMove = reading.WhoseMove
		switch reading.WhoseMove {
		case MoveMine:
			chat.WaitingOn, chat.CheckBackAt = "", nil
			newly = app.setChatNeed(taskID, chat, true)
		case MoveOthers:
			chat.NeedsMe, chat.WaitingOn, chat.CheckBackAt = false, reading.WaitingOn, nil
			if reading.CheckBackMinutes != nil {
				checkBack := app.Now().Add(time.Duration(*reading.CheckBackMinutes) * time.Minute)
				chat.CheckBackAt = &checkBack
			}
		case MoveAgent:
			chat.NeedsMe = false
		}
		chat.ReadingBasedOn = basedOn
		return nil
	})
	var task store.Task
	if loaded, loadErr := app.Store.Load(taskID); loadErr == nil {
		task = *loaded
	}
	if err != nil {
		return task, chat, err
	}
	if newly {
		updated, err := app.unparkTask(taskID)
		if err != nil {
			return task, chat, err
		}
		task = *updated
	}
	details := map[string]any{"chat": chat.ID, "status": chat.StatusLine, "next_action": chat.NextAction,
		"whose_move": reading.WhoseMove, "waiting_on": chat.WaitingOn}
	if chat.CheckBackAt != nil {
		details["check_back"] = chat.CheckBackAt.Format(time.RFC3339)
	}
	app.logEvent(task.ID, event, details)
	return task, chat, nil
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
		if app.summaryJobs.slots == nil {
			app.summaryJobs.slots = make(chan struct{}, readingsAtOnce)
		}
		slots := app.summaryJobs.slots
		if app.summaryJobs.inFlight[key] {
			app.summaryJobs.mutex.Unlock()
			continue
		}
		app.summaryJobs.inFlight[key] = true
		app.summaryJobs.mutex.Unlock()
		app.summaryJobs.running.Add(1)
		go func(turn ChatTurn) {
			defer app.summaryJobs.running.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			app.summarizeTurn(ctx, turn)
		}(turn)
	}
}

// summarizeTurn reads one finished turn and applies it, then alerts when it is the person's
// move. When the reading fails, the turn counts as the person's move and the plain alert goes
// out. Chats running in Orca get no alert from here: Orca alerts on the desktop and the phone.
func (app *App) summarizeTurn(ctx context.Context, turn ChatTurn) {
	reading, err := app.ReadFinishedTurn(ctx, turn.Task, turn.Chat)
	if err == nil {
		task, chat, applyErr := app.applyChatReading(turn.Task.ID, turn.Chat.ID, reading, turn.Chat.ReadingBasedOn, "summary")
		if applyErr == nil {
			turn = ChatTurn{Task: task, Chat: chat}
		}
		err = applyErr
	}
	if err != nil {
		app.logEvent(turn.Task.ID, "summary_failed", map[string]any{"chat": turn.Chat.ID, "error": err.Error()})
		newly := false
		chat, changeErr := app.changeChat(turn.Task.ID, turn.Chat.ID, func(chat *store.Chat) error {
			if chat.ReadingBasedOn.After(turn.Chat.ReadingBasedOn) {
				return errors.New("the chat moved on")
			}
			newly = app.setChatNeed(turn.Task.ID, chat, true)
			return nil
		})
		if changeErr == nil {
			turn.Chat = chat
			if newly {
				if task, unparkErr := app.unparkTask(turn.Task.ID); unparkErr == nil {
					turn.Task = *task
				}
			}
		}
	}
	if app.Config.NotificationsEnabled() && turn.Chat.NeedsMe && !app.alertsComeFromOrca(ctx, turn.Chat) {
		app.sendNotifications(ctx, []Notification{app.waitingNotification(turn)})
	}
}

// Summarize reads the task's main chat now and applies what it says, whatever its state.
func (app *App) Summarize(ctx context.Context, id string) (*store.Task, Reading, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return nil, Reading{}, err
	}
	session, found := app.currentSession(*task)
	if !found {
		return nil, Reading{}, errors.New("no chat to read")
	}
	reading, err := app.ReadFinishedTurn(ctx, *task, session.chat)
	if err != nil {
		return nil, Reading{}, err
	}
	basedOn := session.chat.ReadingBasedOn
	if session.hasTranscript && session.summary.LastActivity.After(basedOn) {
		basedOn = session.summary.LastActivity
	}
	updated, _, err := app.applyChatReading(task.ID, session.chat.ID, reading, basedOn, "summary")
	return &updated, reading, err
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

// alertsComeFromOrca reports whether Orca alerts the person about the chat itself: it runs in
// Orca and Orca is running. Otherwise taskdeck sends the alert.
func (app *App) alertsComeFromOrca(ctx context.Context, chat store.Chat) bool {
	return chat.Surface == store.SurfaceOrca && app.orcaAvailable(ctx)
}
