package app

import (
	"context"
	"fmt"
	"os"

	"taskdeck/internal/store"
)

// ResumeResult says where the task's window is and how to reach it.
type ResumeResult struct {
	Task          *store.Task
	WindowID      string
	Started       string
	Message       string
	AttachCommand string
}

// windowPlan is what a new task window runs, and where.
type windowPlan struct {
	dir         string
	command     []string
	description string
}

// Resume brings a task back: it clears a passed wake time, opens the task's tmux window (or
// selects it when it is already open) and unparks the task. Outside tmux the window is still
// prepared, and the result carries the command that shows it.
func (app *App) Resume(ctx context.Context, id string) (ResumeResult, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return ResumeResult{}, err
	}
	now := app.Now()
	if task.WakeAt != nil && !task.WakeAt.After(now) {
		task.WakeAt = nil
	}
	result := ResumeResult{Task: task, Started: "existing window"}
	windowID, found, err := app.Tmux.FindWindow(ctx, task.ID)
	if err != nil {
		return result, err
	}
	if !found {
		plan := app.planWindow(*task)
		if windowID, err = app.Tmux.OpenWindow(ctx, task.ID, plan.dir, plan.command); err != nil {
			return result, err
		}
		result.Started = plan.description
	}
	if err := app.Tmux.Select(ctx, windowID); err != nil {
		return result, err
	}
	result.WindowID = windowID
	task.Parked = false
	task.LastTouched = now
	if err := app.Store.Save(task); err != nil {
		return result, err
	}
	app.logEvent(task.ID, "resume", map[string]any{"window": windowID, "started": result.Started})
	result.Message = fmt.Sprintf("opened %s (%s)", task.Title, result.Started)
	if !app.Tmux.Inside() {
		result.AttachCommand = app.Tmux.AttachCommand()
		result.Message = fmt.Sprintf("Not inside tmux. %s is ready in window %s:%s; run: %s",
			task.Title, app.Config.TmuxSession, task.ID, result.AttachCommand)
	}
	return result, nil
}

// planWindow decides what a new task window runs.
func (app *App) planWindow(task store.Task) windowPlan {
	return windowPlan{dir: app.workDirOrHome(task), description: "shell"}
}

func (app *App) workDirOrHome(task store.Task) string {
	if dir := task.WorkDir(); dir != "" {
		return dir
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "/"
	}
	return userHome
}
