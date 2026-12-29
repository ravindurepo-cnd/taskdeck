package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
	"taskdeck/internal/workspace"
)

// notifiedRetention is how long a sent notification is remembered, so it is never repeated.
const notifiedRetention = 14 * 24 * time.Hour

// Notification is one desktop alert.
type Notification struct {
	Key      string
	Subtitle string
	Body     string
}

// summaryCache keeps one incremental reader per transcript, so refreshing every few seconds
// only parses what each session appended since the last refresh.
type summaryCache struct {
	mutex   sync.Mutex
	readers map[string]*claude.Reader
}

func newSummaryCache() *summaryCache {
	return &summaryCache{readers: map[string]*claude.Reader{}}
}

func (cache *summaryCache) read(path string) (claude.Summary, error) {
	if cache == nil {
		return claude.Read(path)
	}
	cache.mutex.Lock()
	defer cache.mutex.Unlock()
	reader, ok := cache.readers[path]
	if !ok {
		reader = claude.NewReader(path)
		cache.readers[path] = reader
	}
	return reader.Update()
}

// RefreshHome is one home-screen refresh: sync chats, read finished turns, alert about what
// newly needs the person, write task status into Orca, update the status bar's count, and load
// the board. Only the process holding the background work does more than load the board, and a
// refresh asked for while one is running only loads the board.
func (app *App) RefreshHome(ctx context.Context) (Board, error) {
	if !app.holdBackgroundWork() || !app.refreshing.CompareAndSwap(false, true) {
		return app.LoadBoard()
	}
	defer app.refreshing.Store(false)
	result, syncErr := app.Sync()
	if app.Config.AutoSummaryEnabled() && len(result.FinishedTurns) > 0 {
		app.summarizeTurnsInBackground(ctx, result.FinishedTurns)
		result.NowWaiting = nil
	}
	board, err := app.LoadBoard()
	if err != nil {
		return board, err
	}
	if syncErr != nil {
		board.Problems = append(board.Problems, "sync: "+syncErr.Error())
	}
	if app.Config.NotificationsEnabled() {
		app.sendNotifications(ctx, app.pendingNotifications(ctx, result, board))
	}
	for _, section := range board.Sections {
		for _, ranked := range section.Tasks {
			if len(orcaDirectories(ranked.Chats)) > 0 {
				task := ranked.Task
				app.writeBackToOrca(ctx, &task, ranked.Chats)
			}
		}
	}
	if app.Tmux.Inside() {
		_ = app.Tmux.SetGlobalOption(ctx, workspace.NeedsYouOption, NeedsYouText(board))
		app.clearIdleAssistant(ctx)
		board.AssistantOpen = app.AssistantOpen(ctx)
	}
	return board, nil
}

// NeedsYouText is the status bar's count, empty when nothing needs the user.
func NeedsYouText(board Board) string {
	for _, section := range board.Sections {
		if section.Group == store.GroupNeedsYou && len(section.Tasks) > 0 {
			return fmt.Sprintf("● %d need you", len(section.Tasks))
		}
	}
	return ""
}

// pendingNotifications are the chats that became the person's move without a reading, the
// tasks whose wake time has passed, and the chats whose own check-back time has passed. Keys
// name the exact turn or time, so each is sent once. Chats running in Orca get no "your move"
// alert while Orca is up: Orca sends its own, to the desktop and the phone.
func (app *App) pendingNotifications(ctx context.Context, result SyncResult, board Board) []Notification {
	var notifications []Notification
	for _, turn := range result.NowWaiting {
		if !app.alertsComeFromOrca(ctx, turn.Chat) {
			notifications = append(notifications, app.waitingNotification(turn))
		}
	}
	now := app.Now()
	for _, section := range board.Sections {
		for _, ranked := range section.Tasks {
			task := ranked.Task
			if task.WakeAt != nil && !task.WakeAt.After(now) {
				notifications = append(notifications, Notification{
					Key:      task.ID + ":woke:" + task.WakeAt.UTC().Format(time.RFC3339),
					Subtitle: task.Title + " woke up",
					Body:     valueOr(task.NextAction, valueOr(task.StatusLine, "Back on your list.")),
				})
			}
			for _, chat := range ranked.Chats {
				if chat.CheckBackAt == nil || chat.CheckBackAt.After(now) {
					continue
				}
				subtitle := task.Title + ": time to check back"
				if len(ranked.Chats) >= 2 {
					subtitle = task.Title + " (" + chat.Name + "): time to check back"
				}
				notifications = append(notifications, Notification{
					Key:      task.ID + ":" + chat.ID + ":woke:" + chat.CheckBackAt.UTC().Format(time.RFC3339),
					Subtitle: subtitle,
					Body:     valueOr(chat.NextAction, valueOr(chat.StatusLine, "Back on your list.")),
				})
			}
		}
	}
	return notifications
}

// sendNotifications delivers each notification not sent before and remembers it.
func (app *App) sendNotifications(ctx context.Context, notifications []Notification) {
	if len(notifications) == 0 {
		return
	}
	notified := config.LoadState(app.Home).Notified
	now := app.Now()
	sent := map[string]bool{}
	for _, notification := range notifications {
		if _, done := notified[notification.Key]; done || sent[notification.Key] {
			continue
		}
		if err := app.Notify(ctx, notification); err != nil {
			continue
		}
		sent[notification.Key] = true
	}
	if len(sent) == 0 {
		return
	}
	_ = config.UpdateState(app.Home, func(state *config.State) {
		if state.Notified == nil {
			state.Notified = map[string]time.Time{}
		}
		for key := range sent {
			state.Notified[key] = now
		}
		for key, at := range state.Notified {
			if now.Sub(at) > notifiedRetention {
				delete(state.Notified, key)
			}
		}
	})
}

// NotifyWithOsascript shows a macOS notification through osascript.
func NotifyWithOsascript(runCommand runner.Runner) func(context.Context, Notification) error {
	return func(ctx context.Context, notification Notification) error {
		script := fmt.Sprintf(`display notification %s with title "taskdeck" subtitle %s`,
			appleScriptString(notification.Body), appleScriptString(notification.Subtitle))
		_, err := runCommand.Run(ctx, runner.Command{Name: "osascript", Arguments: []string{"-e", script}})
		return err
	}
}

func appleScriptString(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}
