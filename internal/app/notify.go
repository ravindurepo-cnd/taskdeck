package app

import (
	"context"
	"fmt"
	"os"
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

// summaryCache keeps transcript summaries until the file changes, so refreshing every few
// seconds only re-reads transcripts that grew.
type summaryCache struct {
	mutex   sync.Mutex
	entries map[string]cachedSummary
}

type cachedSummary struct {
	size    int64
	modTime time.Time
	summary claude.Summary
}

func newSummaryCache() *summaryCache {
	return &summaryCache{entries: map[string]cachedSummary{}}
}

func (cache *summaryCache) read(path string) (claude.Summary, error) {
	if cache == nil {
		return claude.Read(path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return claude.Summary{}, err
	}
	cache.mutex.Lock()
	entry, ok := cache.entries[path]
	cache.mutex.Unlock()
	if ok && entry.size == info.Size() && entry.modTime.Equal(info.ModTime()) {
		return entry.summary, nil
	}
	summary, err := claude.Read(path)
	if err != nil {
		return summary, err
	}
	cache.mutex.Lock()
	cache.entries[path] = cachedSummary{size: info.Size(), modTime: info.ModTime(), summary: summary}
	cache.mutex.Unlock()
	return summary, nil
}

// RefreshHome is one home-screen refresh: sync sessions, alert about what newly needs the
// user, update the status bar's count, and load the board.
func (app *App) RefreshHome(ctx context.Context) (Board, error) {
	result, syncErr := app.Sync()
	board, err := app.LoadBoard()
	if err != nil {
		return board, err
	}
	if syncErr != nil {
		board.Problems = append(board.Problems, "sync: "+syncErr.Error())
	}
	if app.Config.NotificationsEnabled() {
		app.sendNotifications(ctx, app.pendingNotifications(result, board))
	}
	if app.Tmux.Inside() {
		_ = app.Tmux.SetGlobalOption(ctx, workspace.NeedsYouOption, NeedsYouText(board))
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

// pendingNotifications are the agents that started waiting in this sync and the tasks
// whose wake time has passed. Keys name the exact turn or wake time, so each is sent once.
func (app *App) pendingNotifications(result SyncResult, board Board) []Notification {
	var notifications []Notification
	for _, task := range result.NowWaiting {
		body := task.StatusLine
		if body == "" {
			body = "The agent finished and is waiting for you."
		}
		notifications = append(notifications, Notification{
			Key:      task.ID + ":waiting:" + task.LastTouched.UTC().Format(time.RFC3339Nano),
			Subtitle: task.Title + ": your move",
			Body:     body,
		})
	}
	now := app.Now()
	for _, section := range board.Sections {
		for _, ranked := range section.Tasks {
			task := ranked.Task
			if task.WakeAt == nil || task.WakeAt.After(now) {
				continue
			}
			body := task.NextAction
			if body == "" {
				body = valueOr(task.StatusLine, "Back on your list.")
			}
			notifications = append(notifications, Notification{
				Key:      task.ID + ":woke:" + task.WakeAt.UTC().Format(time.RFC3339),
				Subtitle: task.Title + " woke up",
				Body:     body,
			})
		}
	}
	return notifications
}

// sendNotifications delivers each notification not sent before and remembers it.
func (app *App) sendNotifications(ctx context.Context, notifications []Notification) {
	if len(notifications) == 0 {
		return
	}
	state := config.LoadState(app.Home)
	if state.Notified == nil {
		state.Notified = map[string]time.Time{}
	}
	now := app.Now()
	sent := false
	for _, notification := range notifications {
		if _, done := state.Notified[notification.Key]; done {
			continue
		}
		if err := app.Notify(ctx, notification); err != nil {
			continue
		}
		state.Notified[notification.Key] = now
		sent = true
	}
	if !sent {
		return
	}
	for key, at := range state.Notified {
		if now.Sub(at) > notifiedRetention {
			delete(state.Notified, key)
		}
	}
	_ = config.SaveState(app.Home, state)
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
